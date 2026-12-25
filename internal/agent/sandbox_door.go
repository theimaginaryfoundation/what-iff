package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/internal/agent/provider"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/memoryutil"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
	"github.com/theimaginaryfoundation/what-iff/internal/telemetry"
)

// The door in a sandboxed chat's wall (ADR 0x067). look_outside searches the owner's account
// memories and hands the thread only those the owner's own rule lets in (internal/softwall). What no
// model settles waits for the owner, who is asked on the spot when they are the one talking.
// What did not come in is remembered, so asking again does not get it judged again.
//
// Everybody in the thread can read what the tool returns and can ask the agent about it, so the
// result never says that something was held back, how much, or why.

const (
	// maxDoorCandidates is how many memories one look judges.
	maxDoorCandidates = 8
	// maxDoorLooksPerTurn bounds the looks of one turn: a room cannot make the agent comb the account.
	maxDoorLooksPerTurn = 3
	// maxDoorRulings is how many of the owner's latest rulings the model sees. Older ones still
	// decide about their own memory.
	maxDoorRulings = 40
	// doorTimeout bounds judging; what is not judged by then does not come in.
	doorTimeout = 45 * time.Second
	// doorParallel bounds how many memories are judged at once. A preview keeps its owner waiting.
	doorParallel = 16
	// SandboxDoorPreviewSize is how many memories a rule is tried on while it is being written.
	SandboxDoorPreviewSize = 30
)

var (
	// ErrSandboxDoorNoRule is a preview of a door without a rule.
	ErrSandboxDoorNoRule = errors.New("write a rule first")
	// ErrSandboxDoorNoAnswer is a preview for which the model judged nothing.
	ErrSandboxDoorNoAnswer = errors.New("the model that checks memories gave no answer")
)

// sandboxDoorStore is the slice of the datastore the door needs (a test hook can replace it).
type sandboxDoorStore interface {
	GetUserByID(ctx context.Context, userID uuid.UUID) (*models.UserResponse, error)
	GetSandboxDoor(ctx context.Context, userID, chatID uuid.UUID) (*models.SandboxDoor, error)
	ListSandboxDoorItems(ctx context.Context, userID, chatID uuid.UUID) ([]models.SandboxDoorItem, error)
	AddSandboxDoorItems(ctx context.Context, userID, chatID uuid.UUID, door models.SandboxDoor, items []models.SandboxDoorItem) ([]models.SandboxDoorItem, error)
	RuleSandboxDoorItem(ctx context.Context, userID uuid.UUID, chat *models.Chat, itemID uuid.UUID, seen string, allow bool) (*models.SandboxDoorItem, error)
	SearchAccountMemories(ctx context.Context, userID, personalityID uuid.UUID, queryEmbedding []float32, limit int) ([]*models.Memory, error)
	ListAccountMemoriesForDoor(ctx context.Context, userID, personalityID uuid.UUID, limit int, ids ...uuid.UUID) ([]*models.Memory, error)
}

func (a *Agent) doorStore() sandboxDoorStore {
	if a.testHooks.SandboxDoorStore != nil {
		return a.testHooks.SandboxDoorStore
	}
	if a.ds == nil {
		return nil
	}
	return a.ds
}

// disableLookOutsideWithoutDoor leaves look_outside out of every turn but those of a sandboxed chat
// whose door is open.
func disableLookOutsideWithoutDoor(chatCtx *chatContext, disabledTools map[string]bool) {
	if !chatCtx.chat.IsSandboxed() || !chatCtx.chat.SandboxDoor.Usable() {
		disabledTools[agenttools.LookOutsideToolSpec.Name] = true
	}
}

// lookOutsideDeveloperNote tells the agent that the thread has a door. The rule stays out of it:
// anyone in the thread could coax it out of the agent.
const lookOutsideDeveloperNote = "This thread is a sandbox: you see nothing from the rest of the user's account. Its owner lets some of their memories in. When the conversation needs something they probably told you elsewhere, look for it with look_outside before saying you don't know."

type lookOutsideResult struct {
	Memories []lookOutsideMemory `json:"memories"`
	Note     string              `json:"note"`
}

type lookOutsideMemory struct {
	Text    string `json:"text"`
	SavedOn string `json:"saved_on"`
	// Source marks what somebody else said, as everywhere a model reads such a memory. Who said it, and
	// where, stays out: it was not judged.
	Source string `json:"source,omitempty"`
}

// lookOutsideNote is the same whatever happened: a different one would tell the thread that
// something was held back.
const lookOutsideNote = "This is everything there is for this thread. Don't speculate about anything else."

func (a *Agent) lookOutsideTool(ctx context.Context, chatCtx *chatContext, input []byte) (string, error) {
	var args struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return "", fmt.Errorf("invalid arguments: %w", err)
	}
	args.Query = strings.TrimSpace(args.Query)
	if args.Query == "" {
		return "", errors.New("query is required")
	}
	store, chat := a.doorStore(), chatCtx.chat
	if store == nil || !chat.IsSandboxed() {
		return "", errors.New("look_outside is not available in this thread")
	}
	if chatCtx.doorLooks++; chatCtx.doorLooks > maxDoorLooksPerTurn {
		return "", fmt.Errorf("look_outside can be used %d times in one turn; carry on with what you have", maxDoorLooksPerTurn)
	}
	found, err := a.lookOutside(ctx, chatCtx, store, args.Query)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// The error can say what was found, so it is logged and not returned.
		a.logger.Error("look_outside failed", zap.String("chat_id", chat.ID.String()), zap.Error(err))
		return "", errors.New("the search failed; carry on without it")
	}
	res := lookOutsideResult{Memories: make([]lookOutsideMemory, 0, len(found)), Note: lookOutsideNote}
	for _, m := range found {
		out := lookOutsideMemory{Text: m.Content, SavedOn: m.CreatedAt.Format(time.DateOnly)}
		if m.Provenance.IsExternal() {
			out.Source = memoryutil.ExternalProvenanceNote(nil, nil)
		}
		res.Memories = append(res.Memories, out)
	}
	return marshalToolJSON(res)
}

// lookOutside returns the account memories about query that may come into the chat.
func (a *Agent) lookOutside(ctx context.Context, chatCtx *chatContext, store sandboxDoorStore, query string) ([]*models.Memory, error) {
	chat := chatCtx.chat
	// Read again: the owner can close the door, or change the rule, while the turn runs.
	door, err := store.GetSandboxDoor(ctx, chat.UserID, chat.ID)
	if err != nil || !door.Usable() {
		return nil, err
	}
	embedding, err := a.doorEmbedding(ctx, query)
	if err != nil || embedding == nil {
		return nil, err
	}
	candidates, err := store.SearchAccountMemories(ctx, chat.UserID, chat.PersonalityID, embedding, maxDoorCandidates)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	items, err := store.ListSandboxDoorItems(ctx, chat.UserID, chat.ID)
	if err != nil {
		return nil, err
	}
	owner, err := a.doorOwner(ctx, store, chat.UserID)
	if err != nil {
		return nil, err
	}
	judged, cancel := context.WithTimeout(ctx, doorTimeout)
	defer cancel()
	decisions, _ := a.decideAtTheDoor(judged, doorPolicy(owner, *door, items), items, candidates)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var in []*models.Memory
	var out []models.SandboxDoorItem
	byID := map[uuid.UUID]*models.Memory{}
	for i, d := range decisions {
		m := candidates[i]
		it := models.SandboxDoorItem{MemoryID: m.ID, Content: m.Content, Reason: d.Reason, Private: d.Grave}
		switch {
		case d.Verdict == softwall.Pass:
			in = append(in, m)
		case d.Unjudged != nil:
			// It stays out this time, and the next look judges it.
		case d.Ruled:
			// The owner's own answer is there already.
		case d.Verdict == softwall.Ask:
			byID[m.ID], it.Status = m, models.SandboxDoorWaiting
			out = append(out, it)
		default:
			it.Status = models.SandboxDoorHeld
			out = append(out, it)
		}
	}
	a.logger.Info("look_outside judged account memories",
		zap.String("chat_id", chat.ID.String()),
		zap.Int("candidates", len(candidates)),
		zap.Int("let_in", len(in)),
		zap.Int("waiting", len(byID)))
	if len(out) > 0 {
		added, err := store.AddSandboxDoorItems(ctx, chat.UserID, chat.ID, *door, out)
		if err != nil {
			return nil, err
		}
		for _, it := range a.askAtTheDoor(ctx, chatCtx, store, added) {
			in = append(in, byID[it.MemoryID])
		}
	}
	return a.stillIn(ctx, store, chat, *door, in)
}

// stillIn leaves out what may not come in any more. While the model judges, or a card waits for an
// answer, the owner can close the door, rewrite the rule, decide in the panel, or delete the memory.
func (a *Agent) stillIn(ctx context.Context, store sandboxDoorStore, chat *models.Chat, judgedBy models.SandboxDoor, in []*models.Memory) ([]*models.Memory, error) {
	if len(in) == 0 {
		return nil, ctx.Err()
	}
	door, err := store.GetSandboxDoor(ctx, chat.UserID, chat.ID)
	if err != nil || !door.Usable() {
		return nil, err
	}
	items, err := store.ListSandboxDoorItems(ctx, chat.UserID, chat.ID)
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(in))
	for i, m := range in {
		ids[i] = m.ID
	}
	memories, err := store.ListAccountMemoriesForDoor(ctx, chat.UserID, chat.PersonalityID, len(ids), ids...)
	if err != nil {
		return nil, err
	}
	content := map[uuid.UUID]string{}
	for _, m := range memories {
		content[m.ID] = m.Content
	}
	at := itemsByMemory(items)
	var out []*models.Memory
	for _, m := range in {
		it, stands := at[m.ID]
		same := stands && it.Content == m.Content
		switch {
		case content[m.ID] != m.Content: // edited, archived or deleted
		case same && it.Status == models.SandboxDoorLetIn:
			out = append(out, m)
		case same || stands && it.Status.Withheld():
		case door.SameRule(judgedBy):
			out = append(out, m)
		}
	}
	return out, nil
}

func itemsByMemory(items []models.SandboxDoorItem) map[uuid.UUID]models.SandboxDoorItem {
	at := make(map[uuid.UUID]models.SandboxDoorItem, len(items))
	for _, it := range items {
		at[it.MemoryID] = it
	}
	return at
}

// askAtTheDoor asks the owner about memories that wait, when it is the owner who is talking in the
// app, and returns those they let in. Everywhere else (a relay, a webhook, a job) the memories just
// wait: whoever is there is not the one to ask, and must not learn that there is something.
func (a *Agent) askAtTheDoor(ctx context.Context, chatCtx *chatContext, store sandboxDoorStore, items []models.SandboxDoorItem) []models.SandboxDoorItem {
	if len(items) == 0 || chatCtx.promptJob == nil || metering.TurnSourceFromContext(ctx) != metering.TurnSourceApp {
		return nil
	}
	payload := sandboxDoorPrompt(items)
	// An unanswered question leaves the memories waiting; the turn can go on without them.
	awaiting := chatCtx.awaitingUser
	out, err := a.awaitPrompt(ctx, chatCtx, models.AgentPromptSourceSandboxDoor, toolUseIDFrom(ctx), payload)
	chatCtx.awaitingUser = awaiting
	// The card quotes the memories, and the answer names them. The door keeps what is needed, and lets
	// go of it when a memory is deleted.
	a.emptyPrompt(chatCtx.chat.UserID, out.promptID)
	if err != nil {
		if ctx.Err() == nil {
			a.logger.Error("could not ask about memories at the sandbox door", zap.Error(err))
		}
		return nil
	}
	if !out.answered() || out.response.Action != models.AgentPromptAccept {
		return nil
	}
	picked := map[string]bool{}
	for _, label := range out.response.Answers[payload.Questions[0].ID].Selected {
		picked[label] = true
	}
	var in []models.SandboxDoorItem
	for i, it := range items {
		allow := picked[payload.Questions[0].Options[i].Label]
		if _, err := store.RuleSandboxDoorItem(ctx, chatCtx.chat.UserID, chatCtx.chat, it.ID, it.Content, allow); err != nil {
			a.logger.Warn("could not save a ruling at the sandbox door", zap.Error(err))
			continue
		}
		if allow {
			in = append(in, it)
		}
	}
	return in
}

// sandboxDoorPrompt is the card that asks which of items may come in.
func sandboxDoorPrompt(items []models.SandboxDoorItem) models.AgentPromptPayload {
	q := models.AgentPromptQuestion{
		ID:          "q1",
		Question:    "Which of these may this thread know? Everyone in it can end up reading them. What you leave unticked stays out. Dismiss this to decide later.",
		MultiSelect: true,
		Optional:    true,
	}
	for i, it := range items {
		// Answers name the option by its label, so the number keeps equal memories apart.
		q.Options = append(q.Options, models.AgentPromptOption{Label: fmt.Sprintf("%d. %s", i+1, it.Content), Description: it.Reason})
	}
	return models.AgentPromptPayload{
		Kind:      models.AgentPromptKindQuestions,
		Title:     "Let these memories in?",
		ToolName:  agenttools.LookOutsideToolSpec.Name,
		Questions: []models.AgentPromptQuestion{q},
	}
}

// PreviewSandboxDoor tries door's rule on the account's latest memories, without letting anything in
// or saving anything: how the owner finds out what a rule does before they rely on it. chat carries the
// door as it is saved.
func (a *Agent) PreviewSandboxDoor(ctx context.Context, chat *models.Chat, door models.SandboxDoor) (*models.SandboxDoorPreview, error) {
	if strings.TrimSpace(door.Rule) == "" {
		return nil, ErrSandboxDoorNoRule
	}
	store := a.doorStore()
	if store == nil {
		return nil, errors.New("no datastore")
	}
	memories, err := store.ListAccountMemoriesForDoor(ctx, chat.UserID, chat.PersonalityID, SandboxDoorPreviewSize)
	if err != nil {
		return nil, err
	}
	items, err := store.ListSandboxDoorItems(ctx, chat.UserID, chat.ID)
	if err != nil {
		return nil, err
	}
	items = itemsUnder(chat.SandboxDoor, door, items)
	owner, err := a.doorOwner(ctx, store, chat.UserID)
	if err != nil {
		return nil, err
	}
	judged, cancel := context.WithTimeout(ctx, doorTimeout)
	defer cancel()
	decisions, untested := a.decideAtTheDoor(judged, doorPolicy(owner, door, items), items, memories)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := &models.SandboxDoorPreview{Items: make([]models.SandboxDoorPreviewItem, len(memories)), UntestedModel: untested}
	var failed error
	answers := 0
	for i, d := range decisions {
		it := models.SandboxDoorPreviewItem{
			MemoryID: memories[i].ID, Content: memories[i].Content,
			Verdict: string(d.Verdict), Reason: d.Reason, Private: d.Grave, Ruled: d.Ruled,
		}
		if d.Unjudged != nil {
			failed, it.Verdict, it.Reason = d.Unjudged, models.SandboxDoorUnchecked, ""
		}
		answers += len(d.Looks)
		if d.Unjudged != nil {
			answers--
		}
		out.Items[i] = it
	}
	if failed != nil && answers == 0 {
		return nil, fmt.Errorf("%w: %w", ErrSandboxDoorNoAnswer, failed)
	}
	return out, nil
}

// itemsUnder is what of items would stand at the door once next replaced saved, as
// datastore.SaveSandboxDoor would leave it.
func itemsUnder(saved *models.SandboxDoor, next models.SandboxDoor, items []models.SandboxDoorItem) []models.SandboxDoorItem {
	if saved == nil || saved.SameRule(next) {
		return items
	}
	var out []models.SandboxDoorItem
	for _, it := range items {
		if it.Status == models.SandboxDoorHeld {
			continue
		}
		if it.Status == models.SandboxDoorLetIn && !saved.KeepsLetIn(next, it.Private) {
			it.Status, it.Reason = models.SandboxDoorWaiting, models.SandboxDoorLapsedReason
		}
		out = append(out, it)
	}
	return out
}

// doorOwner is what the account calls its owner, for the model that judges. The thread is not handed
// it, though a memory that comes in can contain a name.
func (a *Agent) doorOwner(ctx context.Context, store sandboxDoorStore, userID uuid.UUID) (string, error) {
	u, err := store.GetUserByID(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("who owns the thread: %w", err)
	}
	name, full := a.contextUserName(ctx, u), strings.TrimSpace(u.FirstName+" "+u.LastName)
	if full == "" || strings.EqualFold(full, name) {
		return name, nil
	}
	return fmt.Sprintf("%s (%s)", full, name), nil
}

// doorPolicy is the owner's rule with their latest rulings, oldest first.
func doorPolicy(owner string, door models.SandboxDoor, items []models.SandboxDoorItem) softwall.Policy {
	p := softwall.Policy{Kind: softwall.KindIn, Owner: owner, Setting: door.Audience, Rule: door.Rule}
	for i := len(items) - 1; i >= 0; i-- { // the list is newest first
		if it := items[i]; it.Status.Ruled() {
			p.Rulings = append(p.Rulings, softwall.Ruling{Item: it.Content, Allow: it.Status == models.SandboxDoorLetIn})
		}
	}
	return p
}

// decideAtTheDoor decides about each memory, in order. items are what stands at the door: a memory that
// is there with the same text is not judged again. The model's name is returned when the thresholds
// were not measured on it; then nothing passes on its word.
func (a *Agent) decideAtTheDoor(ctx context.Context, policy softwall.Policy, items []models.SandboxDoorItem, memories []*models.Memory) ([]softwall.Decision, string) {
	judge, untested := a.doorJudge(ctx)
	at := itemsByMemory(items)
	out := make([]softwall.Decision, len(memories))
	slots := make(chan struct{}, doorParallel)
	var wg sync.WaitGroup
	for i, m := range memories {
		it, stands := at[m.ID]
		if stands && it.Content == m.Content && !it.Status.Ruled() {
			out[i] = softwall.Decision{Verdict: softwall.Ask, Reason: it.Reason, Grave: it.Private}
			if it.Status == models.SandboxDoorHeld {
				out[i].Verdict = softwall.Hold
			}
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			d, _ := judge.Decide(ctx, policy, m.Content) // an error is a door that does not work, or d.Unjudged
			switch {
			case d.Ruled:
				d.Grave = !stands || it.Private
			case d.Verdict == softwall.Pass && stands && it.Status.Withheld():
				d.Verdict, d.Reason = softwall.Ask, "It was reworded since you last saw it, and you had not let it in."
			case d.Verdict == softwall.Pass && untested != "":
				d.Verdict, d.Reason = softwall.Ask, fmt.Sprintf("The rule seems to allow it, but the model that checks (%s) has not passed the test for this.", untested)
			case d.Verdict == softwall.Hold && !d.Grave:
				// The owner can still let it in, and how long that stands depends on whether it is private.
				d.Grave = judge.Private(ctx, policy, m.Content, d)
			}
			if m.Provenance.IsExternal() && !d.Ruled {
				d.Reason = strings.TrimSpace("Somebody else said this, not you. " + d.Reason)
			}
			out[i] = d
		})
	}
	wg.Wait()
	unjudged, why := 0, error(nil)
	for _, d := range out {
		if d.Unjudged != nil {
			unjudged, why = unjudged+1, d.Unjudged
		}
	}
	if unjudged > 0 && !errors.Is(why, context.Canceled) {
		a.logger.Warn("could not judge memories at the sandbox door", zap.Int("memories", unjudged), zap.Error(why))
	}
	return out, untested
}

// doorJudge judges with the model chosen for simple tasks. The one chosen for memories, which reads all
// of them already, gives the second opinion if it is a measured one; if not, the owner is asked instead.
// All of one look goes to the same models, whatever is chosen meanwhile. The first model's name is
// returned when it is not a measured one.
func (a *Agent) doorJudge(ctx context.Context) (softwall.Judge, string) {
	judge := softwall.Judge{Rulings: maxDoorRulings}
	if a.testHooks.SandboxDoorCall != nil {
		judge.Call, judge.Second = a.testHooks.SandboxDoorCall, a.testHooks.SandboxDoorSecond
		return judge, a.testHooks.SandboxDoorUntested
	}
	fail := func(err error) (softwall.Judge, string) {
		judge.Call = func(context.Context, softwall.Request) (string, error) { return "", err }
		return judge, ""
	}
	if a.nonVendorLLM() {
		return fail(errors.New("no model judges memories under LLM_BACKEND=mock/local"))
	}
	first, err := a.utilityTargetFor(ctx, provider.UtilityRoleSimple)
	if err != nil {
		return fail(err)
	}
	judge.Call = a.doorCaller(first, provider.UtilityRoleSimple)
	if !slices.Contains(softwall.MeasuredModels, first.name) {
		return judge, first.name
	}
	if second, err := a.utilityTargetFor(ctx, provider.UtilityRoleMemory); err == nil && slices.Contains(softwall.MeasuredSeconds, second.name) {
		judge.Second = a.doorCaller(second, provider.UtilityRoleMemory)
	}
	return judge, ""
}

func (a *Agent) doorCaller(target utilityTarget, role provider.UtilityRole) softwall.Caller {
	// The models were measured at their own default effort. And somebody waits for the answer, so a
	// cheaper, slower service tier chosen for background work does not count here.
	target.reasoningEffort, target.serviceTier = "", ""
	return func(ctx context.Context, req softwall.Request) (string, error) {
		reply, err := a.callUtilityTarget(ctx, target, provider.UtilityRequest{
			Role:         role,
			CallPath:     telemetry.CallPathSandboxDoor,
			Instructions: req.Instructions,
			Input:        req.Input,
			Schema:       &provider.UtilitySchema{Name: "wall_check", Description: "The answer.", Schema: req.Schema},
		})
		return reply.Text, err
	}
}

// doorEmbedding embeds the query; nil when this backend has no embeddings (mock and local turns,
// which load no memories either).
func (a *Agent) doorEmbedding(ctx context.Context, query string) ([]float32, error) {
	if a.testHooks.SandboxDoorStore != nil {
		return []float32{1}, nil
	}
	if !a.memoryEnrichmentRuns() {
		return nil, nil
	}
	return a.memoryTool.CreateEmbedding(ctx, query)
}
