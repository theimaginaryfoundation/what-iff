package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"sync"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/metering"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"go.uber.org/zap"
)

// fakeExpressionStore is an in-memory expressionToolStore.
type fakeExpressionStore struct {
	mu          sync.Mutex
	person      *models.Personality
	expressions map[string]uuid.UUID
	files       map[uuid.UUID]*models.FileAttachment
	jobs        map[uuid.UUID]*models.Job

	// enqueue decides what a started run does; nil completes it with nine candidates and bills.
	enqueue    func(keys []string, ref *uuid.UUID, run expressionCandidatesRun) (*models.Job, error)
	enqueued   [][]string
	enqueueRef []*uuid.UUID
	deleted    []uuid.UUID
	sweepable  []*models.Job
	// usedElsewhere are images something other than this personality shows.
	usedElsewhere map[uuid.UUID]bool
	// failGetJob makes that many reads of a job fail.
	failGetJob int
	// failDelete makes DeleteCandidates fail for these ids (they stay).
	failDelete map[uuid.UUID]bool
}

func newFakeExpressionStore(person *models.Personality) *fakeExpressionStore {
	return &fakeExpressionStore{
		person:      person,
		expressions: map[string]uuid.UUID{},
		files:       map[uuid.UUID]*models.FileAttachment{},
		jobs:        map[uuid.UUID]*models.Job{},
	}
}

func (s *fakeExpressionStore) GetPersonality(_ context.Context, _, id uuid.UUID) (*models.Personality, error) {
	if s.person == nil || s.person.ID != id {
		return nil, datastore.ErrPersonalityNotFound
	}
	return s.person, nil
}

func (s *fakeExpressionStore) ListPersonalityExpressions(context.Context, uuid.UUID, uuid.UUID) ([]models.PersonalityExpression, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []models.PersonalityExpression
	for k, id := range s.expressions {
		id := id
		out = append(out, models.PersonalityExpression{ExpressionKey: k, ImageID: &id})
	}
	return out, nil
}

func (s *fakeExpressionStore) GetFileAttachment(_ context.Context, _, id uuid.UUID) (*models.FileAttachment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.files[id]; ok {
		return f, nil
	}
	return nil, datastore.ErrFileAttachmentNotFound
}

func (s *fakeExpressionStore) GetJob(_ context.Context, _, id uuid.UUID) (*models.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failGetJob > 0 {
		s.failGetJob--
		return nil, errors.New("connection reset")
	}
	j, ok := s.jobs[id]
	if !ok {
		return nil, errors.New("job not found")
	}
	cp := *j
	return &cp, nil
}

func (s *fakeExpressionStore) EnqueueCandidates(ctx context.Context, _, _ uuid.UUID, keys []string, ref *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
	s.enqueued = append(s.enqueued, keys)
	s.enqueueRef = append(s.enqueueRef, ref)
	if s.enqueue != nil {
		return s.enqueue(keys, ref, run)
	}
	cands := s.addCandidateRun(keys[:run.uploadCount(len(keys))], run)
	j := s.addJob(models.JobStatusComplete, run.progress(keys, ref, cands))
	run.onGenerated(ctx, cands)
	return j, nil
}

// addCandidateRun makes gallery files for nine candidates, as a run would.
func (s *fakeExpressionStore) addCandidateRun(keys []string, _ expressionCandidatesRun) []ExpressionCandidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	pid := s.person.ID
	out := make([]ExpressionCandidate, 0, len(keys))
	for _, k := range keys {
		id := uuid.New()
		s.files[id] = &models.FileAttachment{ID: id, Name: expressionCellFileName(k), Folder: models.ExpressionFolder(s.person.Name), PersonalityID: &pid}
		out = append(out, ExpressionCandidate{ExpressionKey: k, ImageID: id})
	}
	return out
}

func (s *fakeExpressionStore) addJob(status models.JobStatus, p ExpressionCandidatesProgress) *models.Job {
	b, _ := json.Marshal(p)
	j := &models.Job{ID: uuid.New(), JobType: JobTypeExpressionGrid, Reference: s.person.ID.String(), Status: status, Progress: string(b)}
	s.mu.Lock()
	s.jobs[j.ID] = j
	s.mu.Unlock()
	return j
}

func (s *fakeExpressionStore) DeleteCandidates(_ context.Context, _ uuid.UUID, ids []uuid.UUID) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var errs []error
	for _, id := range ids {
		if s.failDelete[id] {
			errs = append(errs, fmt.Errorf("delete %s: storage unavailable", id))
			continue
		}
		delete(s.files, id)
		s.deleted = append(s.deleted, id)
	}
	return errors.Join(errs...)
}

// CandidateThumbnail returns a tiny fake JPEG for every candidate that still exists.
func (s *fakeExpressionStore) CandidateThumbnail(_ context.Context, _, id uuid.UUID) ([]byte, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.files[id]; !ok {
		return nil, ""
	}
	return []byte("jpeg:" + id.String()), "image/jpeg"
}

func (s *fakeExpressionStore) ListSweepableExpressionCandidateJobs(context.Context, time.Time, int) ([]*models.Job, error) {
	return s.sweepable, nil
}

func (s *fakeExpressionStore) ImagesInUse(_ context.Context, ids []uuid.UUID) (map[uuid.UUID]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := map[uuid.UUID]bool{}
	for _, id := range s.expressions {
		kept[id] = true
	}
	if s.person != nil && s.person.CoverImageID != nil {
		kept[*s.person.CoverImageID] = true
	}
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		if kept[id] || s.usedElsewhere[id] {
			out[id] = true
		}
	}
	return out, nil
}

func (s *fakeExpressionStore) UpdateJobProgress(_ context.Context, _, id uuid.UUID, progress string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if j, ok := s.jobs[id]; ok {
		j.Progress = progress
	}
	return nil
}

// expressionToolFixture is an agent, a personal chat and a fake store.
type expressionToolFixture struct {
	a      *Agent
	store  *fakeExpressionStore
	meter  *recordingMeter
	chat   *models.Chat
	person *models.Personality
}

func newExpressionToolFixture(t *testing.T) *expressionToolFixture {
	t.Helper()
	cover := uuid.New()
	person := &models.Personality{ID: uuid.New(), Name: "Vix", ImageStyle: "auto", CoverImageID: &cover, ExpressionsEnabled: true}
	store := newFakeExpressionStore(person)
	meter := &recordingMeter{allow: true}
	a := &Agent{logger: zap.NewNop(), meter: meter}
	a.testHooks.ExpressionStore = store
	return &expressionToolFixture{
		a:      a,
		store:  store,
		meter:  meter,
		person: person,
		chat:   &models.Chat{ID: uuid.New(), UserID: uuid.New(), PersonalityID: person.ID},
	}
}

// chatCtx is an interactive turn (someone can answer ask_user) unless present is false.
func (f *expressionToolFixture) chatCtx(present bool) *chatContext {
	c := &chatContext{chat: f.chat, userID: f.chat.UserID}
	if present {
		c.promptJob = &models.Job{ID: uuid.New()}
	}
	return c
}

func decodeGenerateResult(t *testing.T, out string) generateExpressionsResult {
	t.Helper()
	var res generateExpressionsResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	return res
}

func TestGenerateExpressionsTool_ReadyAndBilledOnce(t *testing.T) {
	f := newExpressionToolFixture(t)
	f.store.expressions["happy"] = uuid.New() // already has an image: not used as padding

	out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["Smug","in love"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)

	require.Equal(t, "ready", res.Status)
	require.Equal(t, f.person.ID.String(), res.PersonalityID)
	require.NotEmpty(t, res.JobID)
	// The grid is drawn with nine labels, but only the two asked for become candidates.
	require.Len(t, f.store.enqueued[0], 9)
	require.NotContains(t, f.store.enqueued[0], "happy", "padding prefers expressions without an image")
	require.Len(t, res.Candidates, 2)
	require.Equal(t, "smug", res.Candidates[0].Expression)
	require.Equal(t, "in-love", res.Candidates[1].Expression)
	// The card is how the user chooses: the agent is told not to ask over it.
	require.Contains(t, res.Instruction, "card")
	require.Contains(t, res.Instruction, "no ask_user")

	// The cover image is the default reference.
	require.Equal(t, f.person.CoverImageID, f.store.enqueueRef[0])

	// Gated once before the run, billed once after it: one medium OpenAI image.
	require.Equal(t, []string{models.ActionTypeImageGeneration}, f.meter.checks)
	require.Len(t, f.meter.records, 1)
	u := f.meter.records[0]
	require.Equal(t, models.ActionTypeImageGeneration, u.ActionType)
	require.Equal(t, f.chat.UserID, u.UserID)
	require.Equal(t, f.chat.ID.String(), u.ChatID)
	require.Equal(t, string(expressionGridImageQuality), u.ImageQuality)
	require.Equal(t, string(models.ModelProviderOpenAI), u.ImageProvider)
	require.Equal(t, "expression_grid_tool", u.Metadata["path"])
}

func TestGenerateExpressionsTool_TagsTheRunAsTheAgents(t *testing.T) {
	f := newExpressionToolFixture(t)
	var got expressionCandidatesRun
	f.store.enqueue = func(keys []string, ref *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
		got = run
		return f.store.addJob(models.JobStatusComplete, run.progress(keys, ref, f.store.addCandidateRun(keys, run))), nil
	}
	_, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["happy","sad","angry"]}`))
	require.NoError(t, err)
	require.Equal(t, ExpressionCandidatesOriginAgent, got.origin)
	require.Equal(t, f.chat.ID, *got.chatID)
	require.Equal(t, 3, got.requested)
	require.Len(t, f.store.enqueued[0], 9)
	require.Equal(t, 3, got.uploadCount(9))
	require.Equal(t, 9, expressionCandidatesRun{}.uploadCount(9), "the modal's runs keep all nine")
}

func TestGenerateExpressionsTool_Refusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *expressionToolFixture)
		want  string
	}{
		{"out of credits", func(f *expressionToolFixture) { f.meter.allow = false }, "not enough credits"},
		{"sandboxed", func(f *expressionToolFixture) { f.chat.ContextScope = models.ContextScopeSandbox }, "sandboxed"},
		{"no personality", func(f *expressionToolFixture) { f.chat.PersonalityID = uuid.Nil }, "no personality"},
		{"image style none", func(f *expressionToolFixture) { f.person.ImageStyle = models.ImageStyleNone }, "turned off"},
		{"another media job", func(f *expressionToolFixture) {
			f.store.enqueue = func([]string, *uuid.UUID, expressionCandidatesRun) (*models.Job, error) {
				return nil, &ErrPersonalityMediaJobActive{Job: &models.Job{ID: uuid.New()}}
			}
		}, "only one runs at a time"},
		{"bad reference", func(f *expressionToolFixture) {
			f.store.enqueue = func([]string, *uuid.UUID, expressionCandidatesRun) (*models.Job, error) {
				return nil, ErrExpressionReferenceImageNotFound
			}
		}, "reference_image_id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newExpressionToolFixture(t)
			tc.setup(f)
			out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["happy"]}`))
			require.NoError(t, err)
			res := decodeGenerateResult(t, out)
			require.Equal(t, "refused", res.Status)
			require.Contains(t, res.Error, tc.want)
			require.Empty(t, f.meter.records, "nothing billed")
		})
	}
}

func TestGenerateExpressionsTool_BadArgsAreToolErrors(t *testing.T) {
	f := newExpressionToolFixture(t)
	_, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":[]}`))
	require.Error(t, err)
	require.Empty(t, f.store.enqueued)
	require.Empty(t, f.meter.checks)
}

func TestGenerateExpressionsTool_FailedRunIsNotBilled(t *testing.T) {
	f := newExpressionToolFixture(t)
	f.store.enqueue = func(keys []string, ref *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
		j := f.store.addJob(models.JobStatusFailed, run.progress(keys, ref, nil))
		j.Error = "generate grid image: boom"
		return j, nil
	}
	out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["happy"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)
	require.Equal(t, "failed", res.Status)
	require.Contains(t, res.Error, "boom")
	require.Contains(t, res.Instruction, "no credits were charged")
	require.Empty(t, f.meter.records)
}

func TestGenerateExpressionsTool_StillRunningReturnsPending(t *testing.T) {
	oldWait, oldPoll := generateExpressionsMaxWait, generateExpressionsPollEvery
	generateExpressionsMaxWait, generateExpressionsPollEvery = 30*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() { generateExpressionsMaxWait, generateExpressionsPollEvery = oldWait, oldPoll })

	f := newExpressionToolFixture(t)
	f.store.enqueue = func(keys []string, ref *uuid.UUID, run expressionCandidatesRun) (*models.Job, error) {
		return f.store.addJob(models.JobStatusProcessing, run.progress(keys, ref, nil)), nil
	}
	out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["happy"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)
	require.Equal(t, "pending", res.Status)
	require.NotEmpty(t, res.JobID, "the card polls the job")
	require.Contains(t, res.Instruction, "Don't generate again")
}

// The run carries on and is billed whatever the tool answers, so a failed read must not be reported
// to the agent as a failed generation.
func TestGenerateExpressionsTool_FailedStatusReadIsRetried(t *testing.T) {
	oldPoll := generateExpressionsPollEvery
	generateExpressionsPollEvery = 5 * time.Millisecond
	t.Cleanup(func() { generateExpressionsPollEvery = oldPoll })

	f := newExpressionToolFixture(t)
	f.store.failGetJob = 2
	out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"expressions":["happy"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)
	require.Equal(t, "ready", res.Status)
	require.Len(t, res.Candidates, 1)
}

func TestGenerateExpressionsTool_NeedsThePersonThere(t *testing.T) {
	f := newExpressionToolFixture(t)
	out, err := f.a.generateExpressionsTool(context.Background(), f.chatCtx(false), []byte(`{"expressions":["happy"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)
	require.Equal(t, "refused", res.Status)
	require.Contains(t, res.Error, "needs the user here")
	require.Empty(t, f.store.enqueued, "nothing started")
	require.Empty(t, f.meter.checks, "nothing gated or billed")

	// And it isn't offered on such a turn in the first place.
	disabled := map[string]bool{}
	disableLiveUserOnlyToolsWithoutHuman(f.chatCtx(false), disabled)
	require.True(t, disabled[agenttools.GenerateExpressionsToolSpec.Name])
	disabled = map[string]bool{}
	disableLiveUserOnlyToolsWithoutHuman(f.chatCtx(true), disabled)
	require.Empty(t, disabled)
}

func TestGenerateExpressionsTool_ShowsTheModelTheThumbnails(t *testing.T) {
	f := newExpressionToolFixture(t)
	ctx, shown := agenttools.WithResultImages(context.Background())
	out, err := f.a.generateExpressionsTool(ctx, f.chatCtx(true), []byte(`{"expressions":["smug","sad","angry"]}`))
	require.NoError(t, err)
	res := decodeGenerateResult(t, out)
	images := shown.Images()
	require.Len(t, images, 3, "one thumbnail per candidate")
	for i, c := range res.Candidates {
		require.Equal(t, "jpeg:"+c.CandidateID.String(), string(images[i].Data), "in candidate order")
		require.Equal(t, "image/jpeg", images[i].MediaType)
	}
	require.Contains(t, res.Instruction, "thumbnails follow")
}

func TestPadExpressionGridKeys(t *testing.T) {
	// Seven pads needed, seven defaults without an image: the one with an image is left out.
	withImage := map[string]uuid.UUID{"happy": uuid.New()}
	keys := padExpressionGridKeys([]string{"smug", "sad"}, withImage)
	require.Len(t, keys, 9)
	require.Equal(t, []string{"smug", "sad"}, keys[:2])
	require.NotContains(t, keys, "happy")

	// Too few without an image: the rest of the defaults fill in.
	keys = padExpressionGridKeys([]string{"smug", "sad"}, map[string]uuid.UUID{"happy": uuid.New(), "content": uuid.New()})
	require.Len(t, keys, 9)
	require.Equal(t, "happy", keys[8], "an expression with an image only pads last")

	// Every default has an image: the second pass still fills the grid, without duplicates.
	all := map[string]uuid.UUID{}
	for _, k := range ExpressionGridKeys {
		all[k] = uuid.New()
	}
	keys = padExpressionGridKeys([]string{"smug"}, all)
	require.Len(t, keys, 9)
	seen := map[string]bool{}
	for _, k := range keys {
		require.False(t, seen[k], "duplicate %s", k)
		seen[k] = true
	}

	full := append([]string(nil), ExpressionGridKeys...)
	require.Equal(t, full, padExpressionGridKeys(full, nil))
}

// --- billing through the real job body ---

func TestRunExpressionCandidatesJob_BillsOnlyAfterTheCandidatesAreRecorded(t *testing.T) {
	ds, mock, cleanup := newTestDatastore(t)
	defer cleanup()
	a := newTestAgent(ds)
	cands := []ExpressionCandidate{{ExpressionKey: "happy", ImageID: uuid.New()}}
	a.testHooks.GenerateExpressionCandidates = func(context.Context, uuid.UUID, uuid.UUID, []string, *uuid.UUID) ([]ExpressionCandidate, error) {
		return cands, nil
	}
	mock.ExpectExec("UPDATE `jobs`").WillReturnResult(sqlmock.NewResult(0, 1))

	var billed [][]ExpressionCandidate
	run := expressionCandidatesRun{origin: ExpressionCandidatesOriginAgent, onGenerated: func(_ context.Context, c []ExpressionCandidate) {
		billed = append(billed, c)
	}}
	pid := uuid.New()
	got, err := a.runExpressionCandidatesJob(context.Background(), uuid.New(), uuid.New(), pid, ExpressionGridKeys, nil, run)
	require.NoError(t, err)
	require.Equal(t, pid, got)
	require.Equal(t, [][]ExpressionCandidate{cands}, billed)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRunExpressionCandidatesJob_KeepsOnlyTheRequestedCells(t *testing.T) {
	ds, mock, cleanup := newTestDatastore(t)
	defer cleanup()
	a := newTestAgent(ds)
	all := make([]ExpressionCandidate, 0, len(ExpressionGridKeys))
	for _, k := range ExpressionGridKeys {
		all = append(all, ExpressionCandidate{ExpressionKey: k, ImageID: uuid.New()})
	}
	a.testHooks.GenerateExpressionCandidates = func(context.Context, uuid.UUID, uuid.UUID, []string, *uuid.UUID) ([]ExpressionCandidate, error) {
		return all, nil
	}
	mock.ExpectExec("UPDATE `jobs`").WillReturnResult(sqlmock.NewResult(0, 1))

	var got []ExpressionCandidate
	run := expressionCandidatesRun{origin: ExpressionCandidatesOriginAgent, requested: 2, onGenerated: func(_ context.Context, c []ExpressionCandidate) {
		got = c
	}}
	_, err := a.runExpressionCandidatesJob(context.Background(), uuid.New(), uuid.New(), uuid.New(), ExpressionGridKeys, nil, run)
	require.NoError(t, err)
	require.Equal(t, all[:2], got)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestRunExpressionCandidatesJob_FailedGenerationIsNotBilled(t *testing.T) {
	ds, mock, cleanup := newTestDatastore(t)
	defer cleanup()
	a := newTestAgent(ds)
	a.testHooks.GenerateExpressionCandidates = func(context.Context, uuid.UUID, uuid.UUID, []string, *uuid.UUID) ([]ExpressionCandidate, error) {
		return nil, errors.New("slice grid: bad image")
	}
	billed := 0
	run := expressionCandidatesRun{onGenerated: func(context.Context, []ExpressionCandidate) { billed++ }}
	_, err := a.runExpressionCandidatesJob(context.Background(), uuid.New(), uuid.New(), uuid.New(), ExpressionGridKeys, nil, run)
	require.Error(t, err)
	require.Zero(t, billed)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBillExpressionGrid_UsesTheImageMeterPath(t *testing.T) {
	meter := &recordingMeter{allow: true}
	a := &Agent{logger: zap.NewNop(), meter: meter}
	uid, cid, pid := uuid.New(), uuid.New(), uuid.New()
	a.billExpressionGrid(context.Background(), metering.Decision{Allowed: true}, uid, cid, pid, "webhook")
	require.Len(t, meter.records, 1)
	u := meter.records[0]
	require.Equal(t, models.ActionTypeImageGeneration, u.ActionType)
	require.Equal(t, "medium", u.ImageQuality)
	require.Equal(t, "openai", u.ImageProvider)
	require.Equal(t, "webhook", u.Source)
	require.Equal(t, pid.String(), u.Metadata["personality_id"])

	// No meter linked (the open-source build): nothing to do, no panic.
	(&Agent{logger: zap.NewNop()}).billExpressionGrid(context.Background(), metering.Decision{}, uid, cid, pid, "")
}
