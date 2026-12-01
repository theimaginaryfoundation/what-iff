package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// generatedRun adds a completed agent run for keys (requested leading ones) and returns its
// candidate ids by key.
func (f *expressionToolFixture) generatedRun(t *testing.T, keys []string, requested int) (map[string]uuid.UUID, *models.Job) {
	t.Helper()
	chatID := f.chat.ID
	run := expressionCandidatesRun{origin: ExpressionCandidatesOriginAgent, chatID: &chatID, requested: requested}
	cands := f.store.addCandidateRun(keys, run)
	j := f.store.addJob(models.JobStatusComplete, run.progress(keys, nil, cands))
	ids := map[string]uuid.UUID{}
	for _, c := range cands {
		ids[c.ExpressionKey] = c.ImageID
	}
	return ids, j
}

func (f *expressionToolFixture) keep(t *testing.T, present bool, args string) map[uuid.UUID]keepExpressionsOutcome {
	t.Helper()
	out, err := f.a.keepExpressionsTool(context.Background(), f.chatCtx(present), []byte(args))
	require.NoError(t, err)
	var res keepExpressionsResult
	require.NoError(t, json.Unmarshal([]byte(out), &res))
	byID := map[uuid.UUID]keepExpressionsOutcome{}
	for _, r := range res.Results {
		byID[r.CandidateID] = r
	}
	return byID
}

func TestKeepExpressionsTool_WithThePersonPresent(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, _ := f.generatedRun(t, ExpressionGridKeys, 2)
	oldSad := uuid.New()
	f.store.expressions["sad"] = oldSad
	f.store.expressions["content"] = ids["content"] // kept on the card already

	args := fmt.Sprintf(`{"keep":[{"candidate_id":"%s"},{"candidate_id":"%s","expression":"Blissful"},{"candidate_id":"%s"},{"candidate_id":"%s"}],"discard":["%s","%s"]}`,
		ids["happy"], ids["in-love"], ids["sad"], ids["content"], ids["angry"], ids["content"])
	_, err := f.a.keepExpressionsTool(context.Background(), f.chatCtx(true), []byte(args))
	require.Error(t, err, "a candidate both kept and discarded is a bad call")

	args = fmt.Sprintf(`{"keep":[{"candidate_id":"%s"},{"candidate_id":"%s","expression":"Blissful"},{"candidate_id":"%s"},{"candidate_id":"%s"}],"discard":["%s"]}`,
		ids["happy"], ids["in-love"], ids["sad"], ids["content"], ids["angry"])
	got := f.keep(t, true, args)

	require.Equal(t, "kept", got[ids["happy"]].Status)
	require.Equal(t, "kept", got[ids["in-love"]].Status, "padding can be kept when the person chose it")
	require.Equal(t, "blissful", got[ids["in-love"]].Expression, "renamed")
	require.Equal(t, "kept", got[ids["sad"]].Status, "replacing needs the person, who is here")
	require.Equal(t, "already_kept", got[ids["content"]].Status)
	require.Equal(t, "discarded", got[ids["angry"]].Status)

	require.Equal(t, ids["happy"], f.store.expressions["happy"])
	require.Equal(t, ids["in-love"], f.store.expressions["blissful"])
	require.Equal(t, ids["sad"], f.store.expressions["sad"])
	require.Equal(t, []uuid.UUID{ids["angry"]}, f.store.deleted)
}

func TestKeepExpressionsTool_NobodyPresentKeepsOnlyWhatWasAskedFor(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, _ := f.generatedRun(t, ExpressionGridKeys, 3) // happy, content, sad requested
	f.store.expressions["sad"] = uuid.New()

	args := fmt.Sprintf(`{"keep":[{"candidate_id":"%s"},{"candidate_id":"%s","expression":"calm"},{"candidate_id":"%s"},{"candidate_id":"%s"}],"discard":["%s"]}`,
		ids["happy"], ids["content"], ids["sad"], ids["angry"], ids["tired"])
	got := f.keep(t, false, args)

	require.Equal(t, "kept", got[ids["happy"]].Status)
	require.Equal(t, "refused", got[ids["content"]].Status)
	require.Contains(t, got[ids["content"]].Reason, "rename")
	require.Equal(t, "refused", got[ids["sad"]].Status)
	require.Contains(t, got[ids["sad"]].Reason, "already has an image")
	require.Equal(t, "refused", got[ids["angry"]].Status)
	require.Contains(t, got[ids["angry"]].Reason, "nobody asked")
	require.Equal(t, "refused", got[ids["tired"]].Status, "nothing is deleted without the person")
	require.Empty(t, f.store.deleted)
	require.Len(t, f.store.expressions, 2)
}

func TestKeepExpressionsTool_UnknownAndGoneCandidates(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, _ := f.generatedRun(t, ExpressionGridKeys, 9)
	gone := ids["happy"]
	f.store.DeleteCandidates(context.Background(), f.chat.UserID, []uuid.UUID{gone})
	f.store.deleted = nil

	pid := f.person.ID
	stray := uuid.New() // a gallery image of this personality that no run produced
	f.store.files[stray] = &models.FileAttachment{ID: stray, PersonalityID: &pid}
	otherPersona := uuid.New()
	other := uuid.New()
	f.store.files[other] = &models.FileAttachment{ID: other, PersonalityID: &otherPersona}

	got := f.keep(t, true, fmt.Sprintf(`{"keep":[{"candidate_id":"%s"},{"candidate_id":"%s"},{"candidate_id":"%s"}]}`, gone, stray, other))
	require.Contains(t, got[gone].Reason, "gone")
	require.Contains(t, got[stray].Reason, "not a candidate")
	require.Contains(t, got[other].Reason, "not an expression candidate of this thread's personality")
	require.Empty(t, f.store.expressions)
}

func TestKeepExpressionsTool_NeverDeletesWhatIsInUse(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, _ := f.generatedRun(t, ExpressionGridKeys, 9)
	f.store.expressions["smile"] = ids["happy"]
	got := f.keep(t, true, fmt.Sprintf(`{"discard":["%s"]}`, ids["happy"]))
	require.Equal(t, "refused", got[ids["happy"]].Status)
	require.Empty(t, f.store.deleted)
}

func TestKeepExpressionsTool_TwoCandidatesOnOneName(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, _ := f.generatedRun(t, ExpressionGridKeys, 9)
	_, err := f.a.keepExpressionsTool(context.Background(), f.chatCtx(true),
		[]byte(fmt.Sprintf(`{"keep":[{"candidate_id":"%s"},{"candidate_id":"%s","expression":"happy"}]}`, ids["happy"], ids["sad"])))
	require.ErrorContains(t, err, "one image")
	require.Empty(t, f.store.expressions, "nothing saved")
}

func TestKeepExpressionsTool_SandboxedAndNoPersonality(t *testing.T) {
	f := newExpressionToolFixture(t)
	f.chat.ContextScope = models.ContextScopeSandbox
	_, err := f.a.keepExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"discard":["`+uuid.NewString()+`"]}`))
	require.ErrorContains(t, err, "sandboxed")

	f = newExpressionToolFixture(t)
	f.chat.PersonalityID = uuid.Nil
	_, err = f.a.keepExpressionsTool(context.Background(), f.chatCtx(true), []byte(`{"discard":["`+uuid.NewString()+`"]}`))
	require.ErrorContains(t, err, "no personality")
}

// --- sweeper ---

func TestSweepExpressionCandidates_DeletesOnlyUntouchedUnkeptOnes(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.generatedRun(t, ExpressionGridKeys, 9)
	j.UserID = f.chat.UserID
	f.store.sweepable = []*models.Job{j}

	f.store.expressions["happy"] = ids["happy"]        // kept
	*f.person.CoverImageID = ids["content"]            // made the cover
	f.store.files[ids["sad"]].Folder = "favourites"    // moved
	f.store.files[ids["angry"]].Name = "angry-vix.png" // renamed
	msg := uuid.New()
	f.store.files[ids["surprised"]].ChatMessageID = &msg                                     // attached to a message
	f.store.DeleteCandidates(context.Background(), f.chat.UserID, []uuid.UUID{ids["tired"]}) // already gone
	f.store.deleted = nil

	now := time.Now()
	f.a.sweepExpressionCandidatesOnce(context.Background(), now)

	require.ElementsMatch(t, []uuid.UUID{ids["confused"], ids["in-love"], ids["thinking"]}, f.store.deleted)
	p, ok := ParseExpressionCandidatesProgress(f.store.jobs[j.ID].Progress)
	require.True(t, ok)
	require.NotNil(t, p.SweptAt, "marked so it is not listed again")
	require.Len(t, p.Candidates, 9, "the record of the run is kept")
}

func TestSweepExpressionCandidates_PersonalityDeleted(t *testing.T) {
	f := newExpressionToolFixture(t)
	_, j := f.generatedRun(t, ExpressionGridKeys, 9)
	j.Reference = uuid.NewString() // no such personality any more
	f.store.sweepable = []*models.Job{j}
	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())
	require.Empty(t, f.store.deleted)
	p, _ := ParseExpressionCandidatesProgress(f.store.jobs[j.ID].Progress)
	require.NotNil(t, p.SweptAt)
}
