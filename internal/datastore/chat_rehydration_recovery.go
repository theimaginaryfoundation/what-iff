package datastore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/theimaginaryfoundation/what-iff/ent"
	entchat "github.com/theimaginaryfoundation/what-iff/ent/chat"
	"github.com/theimaginaryfoundation/what-iff/ent/job"
	"github.com/theimaginaryfoundation/what-iff/ent/predicate"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/models"

	"github.com/google/uuid"
)

// A thread's summary runs in a goroutine, so it dies with its process and leaves the chat pending
// or processing with nobody working on it. Neither a claim nor remote sync touches such a chat, so
// it has to be released. A live run heartbeats its job, which is how the two are told apart.

// threadRehydrationJobType is the job a summary run holds; its reference is the chat id.
const threadRehydrationJobType = "thread_rehydration"

// ReleaseDeadChatRehydration releases a chat whose summary run has died and reports whether it did,
// so the next claim can start another. The run is dead when its job has gone staleAfter without a
// write. A chat with no unfinished job at all is released once the chat itself has gone that long
// without one: a claim is made just before its job is created. A message sent in the chat is such a
// write, so for a chat without a job this mostly takes effect at startup (ReleaseDeadRehydrations).
// The dead jobs are marked failed.
func (d *Datastore) ReleaseDeadChatRehydration(ctx context.Context, userID, chatID uuid.UUID, staleAfter time.Duration) (released bool, err error) {
	cutoff := time.Now().Add(-staleAfter)
	err = d.inTx(ctx, func(tx *ent.Tx) error {
		// The failed count, not a read before it, decides: of two callers only one fails the job, so
		// the other cannot release the claim the first goes on to make.
		dead, err := failRehydrationJobsTx(ctx, tx, userID, "Interrupted by a server restart",
			job.Reference(chatID.String()), job.UpdatedAtLT(cutoff))
		if err != nil {
			return err
		}
		live, err := tx.Job.Query().Where(unfinishedRehydrationJob(userID), job.Reference(chatID.String())).Exist(ctx)
		if err != nil || live {
			return err
		}
		var idle []predicate.Chat
		if dead == 0 {
			idle = append(idle, entchat.UpdatedAtLT(cutoff))
		}
		released, err = releaseRehydratingChatTx(ctx, tx, userID, chatID, idle...)
		return err
	})
	return released, err
}

// InterruptChatRehydration ends a summary run this process is about to abandon: its job is marked
// failed and its chat released. A run that has already finished is left alone.
func (d *Datastore) InterruptChatRehydration(ctx context.Context, userID, chatID, jobID uuid.UUID, message string) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		n, err := failRehydrationJobsTx(ctx, tx, userID, message, job.ID(jobID))
		if err != nil || n == 0 {
			return err
		}
		_, err = releaseRehydratingChatTx(ctx, tx, userID, chatID)
		return err
	})
}

// FailChatRehydration releases a chat whose summary could not be made, so its next use tries again. A
// chat with no summary in flight is left alone.
func (d *Datastore) FailChatRehydration(ctx context.Context, userID, chatID uuid.UUID) error {
	return d.inTx(ctx, func(tx *ent.Tx) error {
		_, err := releaseRehydratingChatTx(ctx, tx, userID, chatID)
		return err
	})
}

// ReleaseDeadRehydrations runs ReleaseDeadChatRehydration for every chat whose summary job, or whose
// own row while it waits for a summary, has gone staleAfter without a write, and returns how many
// chats it released. One that fails does not stop the others.
func (d *Datastore) ReleaseDeadRehydrations(ctx context.Context, staleAfter time.Duration) (int, error) {
	cutoff := time.Now().Add(-staleAfter)
	owners := map[uuid.UUID]uuid.UUID{} // chat id to its owner's
	jobs, err := d.dbClient.Job.Query().
		Where(
			job.JobType(threadRehydrationJobType),
			job.StatusIn(job.StatusPending, job.StatusProcessing),
			job.UpdatedAtLT(cutoff),
		).
		Select(job.FieldID, job.FieldReference).
		WithOwner(func(q *ent.UserQuery) { q.Select(user.FieldID) }).
		All(ctx)
	if err != nil {
		return 0, err
	}
	for _, j := range jobs {
		if chatID, err := uuid.Parse(j.Reference); err == nil && j.Edges.Owner != nil {
			owners[chatID] = j.Edges.Owner.ID
		}
	}
	// A process that stopped between the claim and its job left no job to find the chat by.
	chats, err := d.dbClient.Chat.Query().
		Where(
			entchat.RehydrationStateIn(models.RehydrationStatePending, models.RehydrationStateProcessing),
			entchat.UpdatedAtLT(cutoff),
		).
		Select(entchat.FieldID).
		WithOwner(func(q *ent.UserQuery) { q.Select(user.FieldID) }).
		All(ctx)
	if err != nil {
		return 0, err
	}
	for _, c := range chats {
		if c.Edges.Owner != nil {
			owners[c.ID] = c.Edges.Owner.ID
		}
	}

	released := 0
	var errs []error
	for chatID, ownerID := range owners {
		ok, err := d.ReleaseDeadChatRehydration(ctx, ownerID, chatID, staleAfter)
		if err != nil {
			errs = append(errs, fmt.Errorf("release chat %s: %w", chatID, err))
		} else if ok {
			released++
		}
	}
	return released, errors.Join(errs...)
}

func unfinishedRehydrationJob(userID uuid.UUID) predicate.Job {
	return job.And(
		ownedByUser(userID),
		job.JobType(threadRehydrationJobType),
		job.StatusIn(job.StatusPending, job.StatusProcessing),
	)
}

func failRehydrationJobsTx(ctx context.Context, tx *ent.Tx, userID uuid.UUID, message string, which ...predicate.Job) (int, error) {
	return tx.Job.Update().
		Where(unfinishedRehydrationJob(userID)).
		Where(which...).
		SetStatus(job.StatusFailed).
		SetError(message).
		Save(ctx)
}

// releaseRehydratingChatTx puts an in-flight chat back in a state ClaimChatRehydration takes:
// failed, or stale for one that already has a summary, since failed with a summary is not claimable.
func releaseRehydratingChatTx(ctx context.Context, tx *ent.Tx, userID, chatID uuid.UUID, which ...predicate.Chat) (bool, error) {
	inFlight := append([]predicate.Chat{
		entchat.ID(chatID),
		entchat.HasOwnerWith(user.ID(userID)),
		entchat.RehydrationStateIn(models.RehydrationStatePending, models.RehydrationStateProcessing),
	}, which...)
	unsummarized := entchat.Or(entchat.CheckpointSummaryIsNil(), entchat.CheckpointSummary(""))
	failed, err := tx.Chat.Update().
		Where(inFlight...).
		Where(unsummarized).
		SetRehydrationState(models.RehydrationStateFailed).
		Save(ctx)
	if err != nil {
		return false, err
	}
	stale, err := tx.Chat.Update().
		Where(inFlight...).
		Where(entchat.Not(unsummarized)).
		SetRehydrationState(models.RehydrationStateStale).
		Save(ctx)
	return failed+stale > 0, err
}
