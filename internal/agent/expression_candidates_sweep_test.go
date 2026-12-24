package agent

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
	"github.com/theimaginaryfoundation/what-iff/internal/storage"
)

// candidateRun adds a completed run of the given origin with a candidate per key and returns the
// candidate ids by key and the job.
func (f *expressionToolFixture) candidateRun(t *testing.T, origin string, keys []string) (map[string]uuid.UUID, *models.Job) {
	t.Helper()
	chatID := f.chat.ID
	run := expressionCandidatesRun{origin: origin, chatID: &chatID}
	cands := f.store.addCandidateRun(keys, run)
	j := f.store.addJob(models.JobStatusComplete, run.progress(keys, nil, cands))
	j.UserID = f.chat.UserID
	ids := map[string]uuid.UUID{}
	for _, c := range cands {
		ids[c.ExpressionKey] = c.ImageID
	}
	return ids, j
}

func sweptAt(t *testing.T, f *expressionToolFixture, jobID uuid.UUID) *time.Time {
	t.Helper()
	p, ok := ParseExpressionCandidatesProgress(f.store.jobs[jobID].Progress)
	require.True(t, ok)
	return p.SweptAt
}

func TestSweepExpressionCandidates_DeletesOnlyUntouchedUnkeptOnes(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, ExpressionGridKeys)
	f.store.sweepable = []*models.Job{j}

	f.store.expressions["happy"] = ids["happy"]        // kept
	*f.person.CoverImageID = ids["content"]            // made the cover
	f.store.files[ids["sad"]].Folder = "favourites"    // moved
	f.store.files[ids["angry"]].Name = "angry-vix.png" // renamed
	msg := uuid.New()
	f.store.files[ids["surprised"]].ChatMessageID = &msg // attached to a message
	delete(f.store.files, ids["tired"])                  // already gone

	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())

	require.ElementsMatch(t, []uuid.UUID{ids["confused"], ids["in-love"], ids["thinking"]}, f.store.deleted)
	require.NotNil(t, sweptAt(t, f, j.ID), "marked so it is not listed again")
	p, _ := ParseExpressionCandidatesProgress(f.store.jobs[j.ID].Progress)
	require.Len(t, p.Candidates, 9, "the record of the run is kept")
}

// The gallery offers a personality's candidates to every other personality too, and picking one does
// not move or rename it.
func TestSweepExpressionCandidates_KeepsImagesUsedElsewhere(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, []string{"happy", "sad"})
	f.store.sweepable = []*models.Job{j}
	f.store.usedElsewhere = map[uuid.UUID]bool{ids["happy"]: true}

	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())

	require.Equal(t, []uuid.UUID{ids["sad"]}, f.store.deleted)
	require.NotNil(t, sweptAt(t, f, j.ID))
}

func TestSweepExpressionCandidates_ModalRunsToo(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginModal, []string{"happy", "sad"})
	f.store.sweepable = []*models.Job{j}
	f.store.expressions["happy"] = ids["happy"]

	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())

	require.Equal(t, []uuid.UUID{ids["sad"]}, f.store.deleted)
	require.NotNil(t, sweptAt(t, f, j.ID))
}

func TestSweepExpressionCandidates_FailedDeleteLeavesTheRunForARetry(t *testing.T) {
	f := newExpressionToolFixture(t)
	ids, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, []string{"happy", "sad"})
	f.store.sweepable = []*models.Job{j}
	f.store.failDelete = map[uuid.UUID]bool{ids["sad"]: true}

	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())
	require.Equal(t, []uuid.UUID{ids["happy"]}, f.store.deleted)
	require.Nil(t, sweptAt(t, f, j.ID), "not marked: the failed one must be retried")

	// The next pass deletes what is left, and only then marks the run.
	f.store.failDelete = nil
	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())
	require.Equal(t, []uuid.UUID{ids["happy"], ids["sad"]}, f.store.deleted)
	require.NotNil(t, sweptAt(t, f, j.ID))
}

func TestSweepExpressionCandidates_PersonalityDeleted(t *testing.T) {
	f := newExpressionToolFixture(t)
	_, j := f.candidateRun(t, ExpressionCandidatesOriginAgent, ExpressionGridKeys)
	j.Reference = uuid.NewString() // no such personality any more
	f.store.sweepable = []*models.Job{j}
	f.a.sweepExpressionCandidatesOnce(context.Background(), time.Now())
	require.Empty(t, f.store.deleted)
	require.NotNil(t, sweptAt(t, f, j.ID))
}

func TestEnqueueExpressionCandidatesJob_TagsTheModalsRuns(t *testing.T) {
	// The modal's entry point tags its runs, so the sweeper can tell them from untagged older ones.
	run := expressionCandidatesRun{origin: ExpressionCandidatesOriginModal}
	p := run.progress(ExpressionGridKeys, nil, nil)
	require.Equal(t, ExpressionCandidatesOriginModal, p.Origin)
}

// A candidate is an ordinary gallery image, so it may have been reused in a chat before the sweep.
// The chat copy shares its stored image and has to keep showing it.
func TestDeleteExpressionImages_KeepsTheImageAChatCopyUses(t *testing.T) {
	a, ds, _, userID, _ := newSkillsAgentFixture(t)
	files := newRecordingFileStore()
	a.fileStore = files
	ctx := context.Background()

	candidate := func(name string) *models.FileAttachment {
		key := "users/u/images/" + name
		att, err := ds.CreateFileAttachment(ctx, userID, models.FileAttachment{Name: name, FileType: "image/png", S3Key: key})
		require.NoError(t, err)
		files.objects[key] = []byte("picture")
		files.objects[storage.FileKeyForImageThumbnail(userID, att.ID)] = []byte("thumbnail")
		return att
	}
	reused, unused := candidate("expression-happy.png"), candidate("expression-sad.png")
	chatCopy, err := ds.CreateFileAttachmentReference(ctx, userID, reused.ID)
	require.NoError(t, err)

	require.NoError(t, a.deleteExpressionImages(ctx, userID, []uuid.UUID{reused.ID, unused.ID}))

	for _, id := range []uuid.UUID{reused.ID, unused.ID} {
		_, err := ds.GetFileAttachment(ctx, userID, id)
		require.ErrorIs(t, err, datastore.ErrFileAttachmentNotFound)
	}
	got, err := ds.GetFileAttachment(ctx, userID, chatCopy.ID)
	require.NoError(t, err)
	require.Equal(t, map[string][]byte{got.S3Key: []byte("picture")}, files.objects, "only the image the copy shows is left")
}
