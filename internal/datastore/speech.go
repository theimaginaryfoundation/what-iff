package datastore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"
	"github.com/google/uuid"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/chatmessage"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	entmodel "github.com/theimaginaryfoundation/what-iff/ent/model"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/speechsegment"
	"github.com/theimaginaryfoundation/what-iff/ent/speechtrack"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// Speech (ADR 0x052): personalities' voices, and the speech tracks replies are read
// aloud from.

var (
	// ErrSpeechTrackNotFound is a track that doesn't exist, or isn't the account's.
	ErrSpeechTrackNotFound = errors.New("speech track not found")
	// ErrSpeechLeaseLost is a worker whose lease on a track lapsed and went to another,
	// or whose track is gone: it stops without writing.
	ErrSpeechLeaseLost = errors.New("the speech track's lease is held by another worker")
	// ErrSpeechSegmentExists is a segment the track already has.
	ErrSpeechSegmentExists = errors.New("the speech track already has this segment")
)

// SetPersonalityVoice sets the personality's voice, or clears it when voice is nil.
// The model must be a speech model the account can use, and the voice one it offers;
// otherwise models.ErrInvalidPersonalityVoice. A personality that isn't the account's
// is ErrPersonalityNotFound.
func (d *Datastore) SetPersonalityVoice(ctx context.Context, userID, personalityID uuid.UUID, voice *models.PersonalityVoice) (*models.Personality, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	owned, err := tx.Personality.Query().
		Where(personality.ID(personalityID), personality.HasUserWith(user.ID(userID))).
		Exist(ctx)
	if err != nil {
		return nil, err
	}
	if !owned {
		return nil, ErrPersonalityNotFound
	}
	update := tx.Personality.UpdateOneID(personalityID)
	if voice == nil {
		update.ClearVoiceModelID().SetVoice("").SetVoiceStyle("").SetVoiceAutoplay(false)
	} else {
		v, err := checkedPersonalityVoiceTx(ctx, tx, userID, *voice)
		if err != nil {
			return nil, err
		}
		update.SetVoiceModelID(v.ModelID).SetVoice(v.Voice).SetVoiceStyle(v.Style).SetVoiceAutoplay(v.Autoplay)
	}
	if _, err := update.Save(ctx); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return d.GetPersonality(ctx, userID, personalityID)
}

// checkedPersonalityVoiceTx is v tidied, or models.ErrInvalidPersonalityVoice when its model isn't
// a speech model the account can use or doesn't offer the voice.
func checkedPersonalityVoiceTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, v models.PersonalityVoice) (models.PersonalityVoice, error) {
	v.Voice, v.Style = strings.TrimSpace(v.Voice), strings.TrimSpace(v.Style)
	if err := v.ValidateStyle(); err != nil {
		return v, err
	}
	if err := assertUserCanUseModelOfKindTx(ctx, tx, userID, v.ModelID, models.ModelKindSpeech); err != nil {
		if errors.Is(err, ErrModelNotFound) {
			return v, fmt.Errorf("%w: not a voice model you can use", models.ErrInvalidPersonalityVoice)
		}
		return v, err
	}
	m, err := tx.Model.Query().Where(entmodel.ID(v.ModelID)).Only(ctx)
	if err != nil {
		return v, err
	}
	if !slices.ContainsFunc(m.SpeechVoices, func(o models.SpeechVoice) bool { return o.ID == v.Voice }) {
		return v, fmt.Errorf("%w: %s doesn't offer the voice %q", models.ErrInvalidPersonalityVoice, m.DisplayName, v.Voice)
	}
	return v, nil
}

func toSpeechTrack(e *ent.SpeechTrack) *models.SpeechTrack {
	t := &models.SpeechTrack{
		ID: e.ID, UserID: e.UserID, ChatID: e.ChatID, MessageID: e.MessageID, JobID: e.JobID,
		ModelID: e.ModelID, Voice: e.Voice, Style: e.Style, VoiceKey: e.VoiceKey,
		Status: models.SpeechTrackStatus(e.Status), ErrorCode: e.ErrorCode, CreatedAt: e.CreatedAt,
		Segments: []models.SpeechSegment{}, WorkerUntil: e.WorkerUntil,
	}
	if e.Autoplay != nil {
		t.Autoplay = models.SpeechAutoplay(*e.Autoplay)
	}
	segs := append([]*ent.SpeechSegment(nil), e.Edges.Segments...)
	slices.SortFunc(segs, func(a, b *ent.SpeechSegment) int { return a.Seq - b.Seq })
	for _, s := range segs {
		t.Segments = append(t.Segments, models.SpeechSegment{
			ID: s.ID, Seq: s.Seq, Text: s.Text, FileKey: s.FileKey, Format: models.AudioFormat(s.Format),
			DurationMS: s.DurationMs, SizeBytes: s.SizeBytes,
		})
	}
	return t
}

// NewSpeechTrack describes a track to find or create.
type NewSpeechTrack struct {
	UserID, ChatID, MessageID, ModelID uuid.UUID
	Voice, Style, VoiceKey             string
}

// FindOrCreateSpeechTrack returns the message's track in this voice, creating it
// open when there is none, and marks it played now. created says which.
func (d *Datastore) FindOrCreateSpeechTrack(ctx context.Context, n NewSpeechTrack) (*models.SpeechTrack, bool, error) {
	now := time.Now()
	find := func() (*ent.SpeechTrack, error) {
		return d.dbClient.SpeechTrack.Query().
			Where(speechtrack.UserID(n.UserID), speechtrack.MessageID(n.MessageID), speechtrack.VoiceKey(n.VoiceKey)).
			WithSegments().
			Only(ctx)
	}
	existing, err := find()
	if err == nil {
		if err := d.dbClient.SpeechTrack.UpdateOneID(existing.ID).SetLastPlayedAt(now).Exec(ctx); err != nil {
			return nil, false, err
		}
		return toSpeechTrack(existing), false, nil
	}
	if !ent.IsNotFound(err) {
		return nil, false, err
	}
	_, err = d.dbClient.SpeechTrack.Create().
		SetUserID(n.UserID).SetChatID(n.ChatID).SetMessageID(n.MessageID).
		SetModelID(n.ModelID).SetVoice(n.Voice).SetStyle(n.Style).SetVoiceKey(n.VoiceKey).
		SetLastPlayedAt(now).
		Save(ctx)
	if ent.IsConstraintError(err) {
		// Another request made it first.
		existing, err = find()
		if err != nil {
			return nil, false, err
		}
		return toSpeechTrack(existing), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	created, err := find()
	if err != nil {
		return nil, false, err
	}
	return toSpeechTrack(created), true, nil
}

// GetSpeechTrack returns the account's track with its segments.
func (d *Datastore) GetSpeechTrack(ctx context.Context, userID, trackID uuid.UUID) (*models.SpeechTrack, error) {
	e, err := d.dbClient.SpeechTrack.Query().
		Where(speechtrack.ID(trackID), speechtrack.UserID(userID)).
		WithSegments().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrSpeechTrackNotFound
	}
	if err != nil {
		return nil, err
	}
	return toSpeechTrack(e), nil
}

// AcquireSpeechWorker claims an open track for a synthesis worker until until, when
// no other worker holds it. It returns the worker's token, which every later write
// names, and whether it got the lease.
func (d *Datastore) AcquireSpeechWorker(ctx context.Context, trackID uuid.UUID, until time.Time) (uuid.UUID, bool, error) {
	token := uuid.New()
	n, err := d.dbClient.SpeechTrack.Update().
		Where(
			speechtrack.ID(trackID),
			speechtrack.StatusEQ(speechtrack.StatusOpen),
			speechtrack.Or(speechtrack.WorkerUntilIsNil(), speechtrack.WorkerUntilLT(time.Now())),
		).
		SetWorkerUntil(until).
		SetWorkerToken(token).
		Save(ctx)
	if err != nil || n != 1 {
		return uuid.Nil, false, err
	}
	return token, true, nil
}

// heldBy is the track while the worker with token holds it.
func heldBy(trackID, token uuid.UUID) predicate.SpeechTrack {
	return speechtrack.And(speechtrack.ID(trackID), speechtrack.WorkerToken(token), speechtrack.StatusEQ(speechtrack.StatusOpen))
}

// RenewSpeechWorker extends a worker's lease on its track, or is ErrSpeechLeaseLost.
func (d *Datastore) RenewSpeechWorker(ctx context.Context, trackID, token uuid.UUID, until time.Time) error {
	n, err := d.dbClient.SpeechTrack.Update().Where(heldBy(trackID, token)).SetWorkerUntil(until).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSpeechLeaseLost
	}
	return nil
}

// AddSpeechSegment records a synthesised segment of a track, for the worker holding it:
// ErrSpeechLeaseLost when it no longer does, ErrSpeechSegmentExists when the track
// already has the segment (so it isn't billed twice).
func (d *Datastore) AddSpeechSegment(ctx context.Context, trackID, token uuid.UUID, s models.SpeechSegment) error {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Touching the row proves the lease and holds it until the segment is in.
	n, err := tx.SpeechTrack.Update().Where(heldBy(trackID, token)).SetUpdatedAt(time.Now()).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrSpeechLeaseLost
	}
	exists, err := tx.SpeechSegment.Query().Where(speechsegment.TrackID(trackID), speechsegment.Seq(s.Seq)).Exist(ctx)
	if err != nil {
		return err
	}
	if exists {
		return ErrSpeechSegmentExists
	}
	if err := tx.SpeechSegment.Create().
		SetTrackID(trackID).SetSeq(s.Seq).SetText(s.Text).SetFileKey(s.FileKey).
		SetFormat(string(s.Format)).SetDurationMs(s.DurationMS).SetSizeBytes(s.SizeBytes).
		Exec(ctx); err != nil {
		return err
	}
	return tx.Commit()
}

// WithdrawSpeechSegments deletes a track's segments from seq on, for the worker holding
// it, returning their files for the caller to delete: segments that no longer match
// what the reply says.
func (d *Datastore) WithdrawSpeechSegments(ctx context.Context, trackID, token uuid.UUID, fromSeq int) ([]string, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	n, err := tx.SpeechTrack.Update().Where(heldBy(trackID, token)).SetUpdatedAt(time.Now()).Save(ctx)
	if err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrSpeechLeaseLost
	}
	segs, err := tx.SpeechSegment.Query().
		Where(speechsegment.TrackID(trackID), speechsegment.SeqGTE(fromSeq)).All(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(segs))
	for _, s := range segs {
		keys = append(keys, s.FileKey)
	}
	if _, err := tx.SpeechSegment.Delete().
		Where(speechsegment.TrackID(trackID), speechsegment.SeqGTE(fromSeq)).Exec(ctx); err != nil {
		return nil, err
	}
	return keys, tx.Commit()
}

// FinishSpeechTrack ends a track's synthesis, releasing the lease. A worker names its
// token, and finishes only a track it still holds; uuid.Nil finishes one no worker holds.
// Either way, a track another worker holds is left to it.
func (d *Datastore) FinishSpeechTrack(ctx context.Context, trackID, token uuid.UUID, status models.SpeechTrackStatus, code string) error {
	where := heldBy(trackID, token)
	if token == uuid.Nil {
		where = speechtrack.And(speechtrack.ID(trackID),
			speechtrack.Or(speechtrack.WorkerUntilIsNil(), speechtrack.WorkerUntilLT(time.Now())))
	}
	_, err := d.dbClient.SpeechTrack.Update().Where(where).
		SetStatus(speechtrack.Status(status)).
		SetErrorCode(code).
		ClearWorkerUntil().
		ClearWorkerToken().
		Save(ctx)
	return err
}

// ReleaseSpeechWorker gives up a worker's lease and leaves its track open, for a worker
// interrupted (its instance shutting down) rather than finished: the next request for the
// track, a poll included, starts another worker where it stopped. A track the worker no
// longer holds is left as it is.
func (d *Datastore) ReleaseSpeechWorker(ctx context.Context, trackID, token uuid.UUID) error {
	_, err := d.dbClient.SpeechTrack.Update().Where(heldBy(trackID, token)).
		ClearWorkerUntil().
		ClearWorkerToken().
		Save(ctx)
	return err
}

// ReopenSpeechTrack opens a failed or stopped track again, keeping the segments it
// has, so asking for it once more tries the rest; it reports whether it did.
func (d *Datastore) ReopenSpeechTrack(ctx context.Context, trackID uuid.UUID) (bool, error) {
	n, err := d.dbClient.SpeechTrack.Update().
		Where(speechtrack.ID(trackID), speechtrack.StatusIn(speechtrack.StatusFailed, speechtrack.StatusStopped)).
		SetStatus(speechtrack.StatusOpen).
		SetErrorCode("").
		Save(ctx)
	return n == 1, err
}

// SpeechTrackFiles is a track the sweeper may delete, with its audio files.
type SpeechTrackFiles struct {
	ID    uuid.UUID
	Files []string
}

// messageGone is a track whose message was deleted: a correlated NOT EXISTS, which looks up
// each track's message by key, rather than NOT IN over the whole messages table.
func messageGone() predicate.SpeechTrack {
	return predicate.SpeechTrack(func(sel *sql.Selector) {
		msgs := sql.Table(chatmessage.Table)
		sel.Where(sql.And(
			sql.NotNull(sel.C(speechtrack.FieldMessageID)),
			sql.NotExists(sql.Select(msgs.C(chatmessage.FieldID)).From(msgs).
				Where(sql.ColumnsEQ(msgs.C(chatmessage.FieldID), sel.C(speechtrack.FieldMessageID)))),
		))
	})
}

// UnlinkedSpeechTrackTTL is how long a turn's track may stay tied to no reply before the
// sweep deletes it: far longer than a turn runs, so only a turn that died leaves one.
const UnlinkedSpeechTrackTTL = 24 * time.Hour

// sweepable is a track to delete: unplayed since cutoff, whose message is gone, or a turn's
// track its turn never tied to a reply.
func sweepable(cutoff time.Time) predicate.SpeechTrack {
	return speechtrack.Or(
		speechtrack.LastPlayedAtLT(cutoff),
		messageGone(),
		speechtrack.And(speechtrack.MessageIDIsNil(), speechtrack.CreatedAtLT(time.Now().Add(-UnlinkedSpeechTrackTTL))),
	)
}

// SweepableSpeechTracks lists up to limit tracks to delete: unplayed since cutoff, or
// whose message is gone. Deleting them takes them off the list, so each sweep reaches
// further.
func (d *Datastore) SweepableSpeechTracks(ctx context.Context, cutoff time.Time, limit int) ([]SpeechTrackFiles, error) {
	rows, err := d.dbClient.SpeechTrack.Query().
		Where(sweepable(cutoff)).
		Order(ent.Asc(speechtrack.FieldLastPlayedAt)).
		WithSegments().
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]SpeechTrackFiles, 0, len(rows))
	for _, t := range rows {
		f := SpeechTrackFiles{ID: t.ID}
		for _, s := range t.Edges.Segments {
			f.Files = append(f.Files, s.FileKey)
		}
		out = append(out, f)
	}
	return out, nil
}

// SweepSpeechTrack deletes a track the sweeper listed, with its segments' rows, if it
// is still sweepable: one played since it was listed is kept. It returns the files of
// the segments it deleted, for the caller to delete after, and whether it deleted it.
func (d *Datastore) SweepSpeechTrack(ctx context.Context, trackID uuid.UUID, cutoff time.Time) ([]string, bool, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()
	// Locks the row against a Listen marking it played until the delete commits.
	n, err := tx.SpeechTrack.Update().Where(speechtrack.ID(trackID), sweepable(cutoff)).SetUpdatedAt(time.Now()).Save(ctx)
	if err != nil || n == 0 {
		return nil, false, err
	}
	segs, err := tx.SpeechSegment.Query().Where(speechsegment.TrackID(trackID)).All(ctx)
	if err != nil {
		return nil, false, err
	}
	keys := make([]string, 0, len(segs))
	for _, s := range segs {
		keys = append(keys, s.FileKey)
	}
	if _, err := tx.SpeechSegment.Delete().Where(speechsegment.TrackID(trackID)).Exec(ctx); err != nil {
		return nil, false, err
	}
	if err := tx.SpeechTrack.DeleteOneID(trackID).Exec(ctx); err != nil {
		return nil, false, err
	}
	return keys, true, tx.Commit()
}

// DeleteSpeechTrack deletes a track and its segments' rows; its files are the
// caller's to delete first.
func (d *Datastore) DeleteSpeechTrack(ctx context.Context, trackID uuid.UUID) error {
	if _, err := d.dbClient.SpeechSegment.Delete().Where(speechsegment.TrackID(trackID)).Exec(ctx); err != nil {
		return err
	}
	err := d.dbClient.SpeechTrack.DeleteOneID(trackID).Exec(ctx)
	if ent.IsNotFound(err) {
		return nil
	}
	return err
}

// Autoplay (ADR 0x052 §9).

// NewTurnSpeechTrack is the track a turn makes for its reply when the chat reads
// replies aloud as they arrive.
type NewTurnSpeechTrack struct {
	UserID, ChatID, JobID, ModelID uuid.UUID
	Voice, Style, VoiceKey         string
}

// CreateTurnSpeechTrack makes a turn's track, pending autoplay, with no reply yet, and
// records it on the turn's job so the client watching the turn finds it.
func (d *Datastore) CreateTurnSpeechTrack(ctx context.Context, n NewTurnSpeechTrack) (*models.SpeechTrack, error) {
	e, err := d.dbClient.SpeechTrack.Create().
		SetUserID(n.UserID).SetChatID(n.ChatID).SetJobID(n.JobID).
		SetModelID(n.ModelID).SetVoice(n.Voice).SetStyle(n.Style).SetVoiceKey(n.VoiceKey).
		SetAutoplay(speechtrack.AutoplayPending).
		SetLastPlayedAt(time.Now()).
		Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := d.dbClient.Job.UpdateOneID(n.JobID).SetSpeechTrackID(e.ID).Exec(ctx); err != nil {
		return nil, err
	}
	return toSpeechTrack(e), nil
}

// SpeechTrackTurn reports, for a turn's track, whether its run is still at work and the reply
// it saved, if any. A run that is gone, or that a worker left mid-way, is not at work.
func (d *Datastore) SpeechTrackTurn(ctx context.Context, jobID uuid.UUID) (running bool, replyID *uuid.UUID, err error) {
	j, err := d.dbClient.Job.Query().Where(job.ID(jobID)).Only(ctx)
	if ent.IsNotFound(err) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	running, err = d.dbClient.Job.Query().Where(job.ID(jobID), unfinishedTurnRun(time.Now())).Exist(ctx)
	if err != nil {
		return false, nil, err
	}
	return running, j.ResultID, nil
}

// LinkSpeechTrack ties a turn's track to the reply it saved.
func (d *Datastore) LinkSpeechTrack(ctx context.Context, trackID, messageID uuid.UUID) error {
	return d.dbClient.SpeechTrack.UpdateOneID(trackID).SetMessageID(messageID).Exec(ctx)
}

// ClaimSpeechTrack moves the account's pending track to played, for the one client that
// will play it, and reports whether it did. A pending track older than a day is skipped
// instead: a reply from yesterday isn't read out on arrival.
func (d *Datastore) ClaimSpeechTrack(ctx context.Context, userID, trackID uuid.UUID) (bool, error) {
	now := time.Now()
	n, err := d.dbClient.SpeechTrack.Update().
		Where(
			speechtrack.ID(trackID), speechtrack.UserID(userID),
			speechtrack.AutoplayEQ(speechtrack.AutoplayPending),
			speechtrack.CreatedAtGT(now.Add(-models.AutoplayMaxAge)),
		).
		SetAutoplay(speechtrack.AutoplayPlayed).
		SetLastPlayedAt(now).
		Save(ctx)
	if err != nil || n == 1 {
		return n == 1, err
	}
	_, err = d.dbClient.SpeechTrack.Update().
		Where(speechtrack.ID(trackID), speechtrack.UserID(userID), speechtrack.AutoplayEQ(speechtrack.AutoplayPending)).
		SetAutoplay(speechtrack.AutoplaySkipped).
		Save(ctx)
	return false, err
}

// SkipSpeechTrack marks the account's pending track skipped: it won't be read out on
// arrival, and keeps its Listen button.
func (d *Datastore) SkipSpeechTrack(ctx context.Context, userID, trackID uuid.UUID) error {
	_, err := d.dbClient.SpeechTrack.Update().
		Where(speechtrack.ID(trackID), speechtrack.UserID(userID), speechtrack.AutoplayEQ(speechtrack.AutoplayPending)).
		SetAutoplay(speechtrack.AutoplaySkipped).
		Save(ctx)
	return err
}

// SkipPendingSpeechTracks skips every pending track in the chat, when the chat stops
// reading replies aloud.
func (d *Datastore) SkipPendingSpeechTracks(ctx context.Context, userID, chatID uuid.UUID) error {
	_, err := d.dbClient.SpeechTrack.Update().
		Where(speechtrack.UserID(userID), speechtrack.ChatID(chatID), speechtrack.AutoplayEQ(speechtrack.AutoplayPending)).
		SetAutoplay(speechtrack.AutoplaySkipped).
		Save(ctx)
	return err
}

// PendingSpeechTracks lists the chat's tracks waiting to be read out on arrival, newest
// first.
func (d *Datastore) PendingSpeechTracks(ctx context.Context, userID, chatID uuid.UUID) ([]*models.SpeechTrack, error) {
	rows, err := d.dbClient.SpeechTrack.Query().
		Where(speechtrack.UserID(userID), speechtrack.ChatID(chatID), speechtrack.AutoplayEQ(speechtrack.AutoplayPending)).
		Order(ent.Desc(speechtrack.FieldCreatedAt)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]*models.SpeechTrack, len(rows))
	for i, r := range rows {
		out[i] = toSpeechTrack(r)
	}
	return out, nil
}

// SpeechTrackState is a track's autoplay and status, read by the turn that follows it.
func (d *Datastore) SpeechTrackState(ctx context.Context, trackID uuid.UUID) (models.SpeechAutoplay, models.SpeechTrackStatus, error) {
	e, err := d.dbClient.SpeechTrack.Query().Where(speechtrack.ID(trackID)).
		Select(speechtrack.FieldAutoplay, speechtrack.FieldStatus).Only(ctx)
	if ent.IsNotFound(err) {
		return "", "", ErrSpeechTrackNotFound
	}
	if err != nil {
		return "", "", err
	}
	var a models.SpeechAutoplay
	if e.Autoplay != nil {
		a = models.SpeechAutoplay(*e.Autoplay)
	}
	return a, models.SpeechTrackStatus(e.Status), nil
}

// SetChatVoiceAutoplay sets the chat's autoplay override; nil follows the personality.
func (d *Datastore) SetChatVoiceAutoplay(ctx context.Context, userID, chatID uuid.UUID, autoplay *bool) error {
	update := d.dbClient.Chat.Update().Where(chat.ID(chatID), chat.HasOwnerWith(user.ID(userID)))
	if autoplay == nil {
		update.ClearVoiceAutoplay()
	} else {
		update.SetVoiceAutoplay(*autoplay)
	}
	n, err := update.Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrChatNotFound
	}
	return nil
}
