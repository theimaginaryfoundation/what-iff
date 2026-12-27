package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Content moderation (ADR 0x055). A build can check the text of a turn before the model sees it and,
// optionally, the reply before it is saved, and refuse the turn when the check blocks it. Nothing
// in this repository sets the seam, so by default no turn is checked and nothing changes.

// ModerationStage aliases models.ModerationStage: which text a check looks at.
type ModerationStage = models.ModerationStage

const (
	ModerationStageInput  = models.ModerationStageInput
	ModerationStageOutput = models.ModerationStageOutput
)

// Turn paths a check can come from (ModerationCheck.Path).
const (
	// ModerationPathSend: a new message (HandleUserMessage), checked before it is stored.
	ModerationPathSend = "send"
	// ModerationPathRetry: a saved user message answered again after a failure (RetryUserChatMessage).
	ModerationPathRetry = "retry"
	// ModerationPathRegenerate: a turn answered again (RegenerateTurn), before its replies are taken back.
	ModerationPathRegenerate = "regenerate"
	// ModerationPathRun: a run whose start did not check its message (a scheduled or synchronous run,
	// or a path added later); checked as the run starts. A scheduled run's prompt and a webhook's
	// background message are never stored as messages, so their check has no UserMessageID.
	ModerationPathRun = "run"
	// ModerationPathReply: the reply, for an output check.
	ModerationPathReply = "reply"
)

// ModerationCheck is one piece of a turn's text to check.
type ModerationCheck struct {
	Stage ModerationStage
	// Path is the turn path the check comes from (ModerationPath…).
	Path   string
	UserID uuid.UUID
	ChatID uuid.UUID
	// UserMessageID is the user message the turn answers; uuid.Nil on a new send, which is checked
	// before the message is stored, and for a run's prompt, which never is.
	UserMessageID uuid.UUID
	// JobID is the run that is checking (uuid.Nil before a run exists). A scheduled run's is its
	// ticket in the chat's turn queue, not the agent job it runs.
	JobID uuid.UUID
	// Text is the user message (input) or the reply (output). It may be empty (a message with only
	// attachments, or a prompt the app wrote itself, such as the welcome message's): a build may
	// still refuse the turn, for instance for an account it holds back.
	Text string
}

// ModerationVerdict is a build's answer to a check. Only Blocked changes what the turn does; the
// other fields are passed on to the caller in models.ContentBlockedError.
type ModerationVerdict struct {
	// Blocked refuses the turn. A check that only records what it found answers false.
	Blocked bool
	// Categories names what the text was blocked for, in the build's own vocabulary.
	Categories []string
	// Strikes and StrikeLimit are how many standing violations the sender has and how many the
	// build allows before it holds the account back (0: no limit). Suspended says the sender is
	// held back now, so every turn is refused until someone reviews the account.
	Strikes     int
	StrikeLimit int
	Suspended   bool
}

// moderateTurnText, when non-nil, checks a piece of a turn's text (see ModerationCheck). Nil in the
// open-source build: no turn is checked.
//
// It is called on every turn path, once per check:
//   - input, before anything is stored or started: a new send, a retry and a regenerate;
//   - input, as the run starts, for a run its start did not check (ModerationPathRun);
//   - output, with the reply's final text, before the reply is saved, on every model path.
//
// A blocked input refuses the turn: a new send stores nothing, a retry or a regenerate starts no
// run (and takes no reply back), a run fails. A blocked reply fails the run without saving the
// reply, partial or whole. Either way the error is a *models.ContentBlockedError (errors.Is
// ErrContentBlocked), and a failed run records models.ErrCodeContentBlocked on its job.
//
// Return an error only to refuse the turn because the check could not run (fail closed); the turn
// then fails with ErrModerationUnavailable. A build that lets turns through when its checker is
// down (fail open) logs the problem and answers an empty verdict instead.
//
// Replies stream to the job's draft while they are generated, so an output check happens after a
// client following the draft may have seen part of the reply; it keeps the reply out of the chat
// and its history, not off the wire.
var moderateTurnText func(ctx context.Context, a *Agent, check ModerationCheck) (ModerationVerdict, error)

// ErrContentBlocked matches every *models.ContentBlockedError; ErrModerationUnavailable is a check
// that could not run. Both are the models package's.
var (
	ErrContentBlocked        = models.ErrContentBlocked
	ErrModerationUnavailable = models.ErrModerationUnavailable
)

// ErrPromptNotChecked is the error of a run refused before it did anything, because its prompt could
// not be checked: running it again later repeats nothing. It comes with ErrModerationUnavailable,
// which on its own can also mean a reply that could not be checked, after the model and its tools ran.
var ErrPromptNotChecked = errors.New("the prompt could not be checked")

// moderate runs the build's check, if there is one, and turns a blocking verdict into a
// *models.ContentBlockedError and a failed check into ErrModerationUnavailable.
func (a *Agent) moderate(ctx context.Context, check ModerationCheck) error {
	if moderateTurnText == nil {
		return nil
	}
	v, err := moderateTurnText(ctx, a, check)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrModerationUnavailable, err)
	}
	if !v.Blocked {
		return nil
	}
	return &models.ContentBlockedError{
		Stage:       check.Stage,
		Categories:  v.Categories,
		Strikes:     v.Strikes,
		StrikeLimit: v.StrikeLimit,
		Suspended:   v.Suspended,
	}
}

// moderateSavedUserMessage checks a stored user message before path answers it again, and marks
// it checked so the run does not check it a second time.
func (a *Agent) moderateSavedUserMessage(ctx context.Context, userID uuid.UUID, msg *models.ChatMessage, path string) error {
	if moderateTurnText == nil || msg == nil {
		return nil
	}
	if err := a.moderate(ctx, ModerationCheck{
		Stage:         ModerationStageInput,
		Path:          path,
		UserID:        userID,
		ChatID:        msg.ChatID,
		UserMessageID: msg.ID,
		Text:          msg.Message,
	}); err != nil {
		return err
	}
	msg.ModerationChecked = true
	return nil
}

// moderateRunInput checks the message a run answers when nothing checked it before the run
// started (ModerationPathRun). Only a person's message is checked.
func (a *Agent) moderateRunInput(ctx context.Context, job *models.Job, msg *models.ChatMessage) error {
	if moderateTurnText == nil || msg == nil || msg.ModerationChecked {
		return nil
	}
	if msg.Origin != "" && msg.Origin != models.MessageOriginUser {
		return nil
	}
	check := ModerationCheck{
		Stage:         ModerationStageInput,
		Path:          ModerationPathRun,
		ChatID:        msg.ChatID,
		UserMessageID: msg.ID,
		Text:          msg.Message,
	}
	if job != nil {
		check.UserID = job.UserID
		check.JobID = job.ID
	}
	if err := a.moderate(ctx, check); err != nil {
		return err
	}
	msg.ModerationChecked = true
	return nil
}

// moderateRunPrompt checks the prompt of a run that stores no user message (ModerationPathRun): a
// scheduled run or a webhook's background message. run is the run's job or queue ticket, nil when it
// has neither. A prompt the app wrote is checked with no text: its words are not the person's, but
// the account may still be held back.
func (a *Agent) moderateRunPrompt(ctx context.Context, userID, chatID uuid.UUID, run *models.Job, prompt string, appWritten bool) error {
	check := ModerationCheck{
		Stage:  ModerationStageInput,
		Path:   ModerationPathRun,
		UserID: userID,
		ChatID: chatID,
	}
	if run != nil {
		check.JobID = run.ID
	}
	if !appWritten {
		check.Text = prompt
	}
	err := a.moderate(ctx, check)
	if errors.Is(err, ErrModerationUnavailable) {
		return fmt.Errorf("%w: %w", ErrPromptNotChecked, err)
	}
	return err
}

// moderateReply checks a turn's reply before it is saved.
func (a *Agent) moderateReply(ctx context.Context, userID uuid.UUID, userMessage *models.ChatMessage, chatCtx *chatContext, text string) error {
	if moderateTurnText == nil {
		return nil
	}
	check := ModerationCheck{
		Stage:  ModerationStageOutput,
		Path:   ModerationPathReply,
		UserID: userID,
		JobID:  chatCtx.turnJobID(),
		Text:   text,
	}
	if userMessage != nil {
		check.ChatID = userMessage.ChatID
		check.UserMessageID = userMessage.ID
	}
	return a.moderate(ctx, check)
}

// failsWithoutPartial reports whether a failed run must not keep the reply it streamed: a reply
// blocked by moderation is not saved, not even in part.
func failsWithoutPartial(err error) bool {
	return errors.Is(err, ErrContentBlocked) || errors.Is(err, ErrModerationUnavailable)
}
