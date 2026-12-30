package datastore

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/theimaginaryfoundation/what-iff/ent"
	"github.com/theimaginaryfoundation/what-iff/ent/personality"
	"github.com/theimaginaryfoundation/what-iff/ent/user"
	"github.com/theimaginaryfoundation/what-iff/internal/i18n"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// ErrScratchpadFull is returned by AppendPersonalityScratchpad when the note would take the
// scratchpad past its hard ceiling. The checkpoint rewrite condenses the scratchpad and frees
// the room again.
var ErrScratchpadFull = errors.New("scratchpad is full")

// ErrScratchpadChanged is returned by EditSandboxScratchpad when saving the edit would undo a change
// the editor hasn't seen.
var ErrScratchpadChanged = errors.New("scratchpad was changed since it was read")

// scratchpadNoteSeparator sits between appended notes.
const scratchpadNoteSeparator = "\n\n"

// JoinScratchpadNote returns current with note appended after a blank line (just note when
// current is empty).
func JoinScratchpadNote(current, note string) string {
	current = strings.TrimRight(current, " \t\r\n")
	if current == "" {
		return note
	}
	return current + scratchpadNoteSeparator + note
}

// AppendPersonalityScratchpad appends note to the personality's scratchpad and returns the
// updated personality. maxChars (characters, not bytes; <= 0 means no ceiling) bounds the
// result: past it nothing is saved and the error wraps ErrScratchpadFull.
//
// An append keeps every earlier line, so unlike a replace it does not push the previous version
// onto ScratchpadHistory: a run of appended notes would otherwise push the last checkpoint
// rewrites out of the ten-entry history.
func (d *Datastore) AppendPersonalityScratchpad(ctx context.Context, userID, personalityID uuid.UUID, note string, maxChars int) (*models.Personality, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	current, err := d.lockOwnedPersonalityTx(ctx, tx, userID, personalityID)
	if err != nil {
		return nil, rollbackWith(tx, d.logger, err)
	}

	updated := JoinScratchpadNote(current.Scratchpad, note)
	if maxChars > 0 && utf8.RuneCountInString(updated) > maxChars {
		return nil, rollbackWith(tx, d.logger, ErrScratchpadFull)
	}

	saved, err := tx.Personality.UpdateOneID(personalityID).
		SetScratchpad(updated).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "personality"), zap.Error(err))
		return nil, rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}
	return toPersonalityModel(saved), nil
}

// RewritePersonalityScratchpad saves a checkpoint rewrite that was generated from base, the
// scratchpad as read before the rewrite began. Notes appended while the rewrite was being
// generated are kept: when the stored scratchpad still starts with base, whatever follows base
// is appended to rewritten, to be condensed by the next checkpoint. Base is compared without its
// trailing whitespace, which an append trims. A stored scratchpad that no longer starts with base
// (replaced in the meantime) is overwritten, as UpdatePersonalityScratchpad would. Either way the previous version goes onto ScratchpadHistory.
func (d *Datastore) RewritePersonalityScratchpad(ctx context.Context, userID, personalityID uuid.UUID, base, rewritten string) (*models.Personality, error) {
	tx, err := d.dbClient.Tx(ctx)
	if err != nil {
		d.logger.Error(i18n.T("tx.start_failed"), zap.Error(err))
		return nil, err
	}
	defer func() {
		if v := recover(); v != nil {
			tx.Rollback()
			panic(v)
		}
	}()

	current, err := d.lockOwnedPersonalityTx(ctx, tx, userID, personalityID)
	if err != nil {
		return nil, rollbackWith(tx, d.logger, err)
	}

	updated := rewrittenKeepingLateNotes(current.Scratchpad, base, rewritten)
	saved, err := tx.Personality.UpdateOneID(personalityID).
		SetScratchpad(updated).
		SetScratchpadHistory(buildScratchpadHistory(current.Scratchpad, current.ScratchpadHistory)).
		Save(ctx)
	if err != nil {
		d.logger.Error(i18n.T1("update.failed", "Entity", "personality"), zap.Error(err))
		return nil, rollbackWith(tx, d.logger, err)
	}
	if err := tx.Commit(); err != nil {
		d.logger.Error(i18n.T("tx.commit_failed"), zap.Error(err))
		return nil, err
	}
	return toPersonalityModel(saved), nil
}

// rewrittenKeepingLateNotes is rewritten plus whatever was appended to stored after base was read.
// When stored no longer starts with base it was replaced meanwhile, and rewritten replaces it in turn.
func rewrittenKeepingLateNotes(stored, base, rewritten string) string {
	late, ok := notesAddedSince(stored, base)
	if !ok || late == "" {
		return rewritten
	}
	return JoinScratchpadNote(rewritten, late)
}

// notesAddedSince is what was appended to a scratchpad after base was read, or false when stored is
// not base with something appended.
//
// An append stores base without its trailing whitespace (JoinScratchpadNote), so base is compared
// trimmed: a note appended to "facts" followed by blank lines, spaces or CRLF is stored as
// "facts", a blank line, then the note. What follows the trimmed base must start a new line or be
// blank: "facts" edited to "factsheet" is a replacement, not a note, and "facts " is still "facts".
// isSameOrAddedTo in web/app's scratchpad.service.ts is the same rule.
func notesAddedSince(stored, base string) (string, bool) {
	base = strings.TrimRight(base, " \t\r\n")
	rest, ok := strings.CutPrefix(stored, base)
	if !ok {
		return "", false
	}
	late := strings.TrimSpace(rest)
	if base != "" && late != "" && !strings.HasPrefix(rest, "\n") && !strings.HasPrefix(rest, "\r\n") {
		return "", false
	}
	return late, true
}

// lockOwnedPersonalityTx loads userID's personality inside tx, locking the row on dialects that
// support it, so that writes derived from what it reads (the scratchpad and its history, the prompt
// and its change log) cannot lose one made in between.
func (d *Datastore) lockOwnedPersonalityTx(ctx context.Context, tx *ent.Tx, userID, personalityID uuid.UUID) (*ent.Personality, error) {
	p, err := tx.Personality.Query().
		Where(personality.ID(personalityID), personality.HasUserWith(user.ID(userID))).
		Modify(lockRowForUpdate).
		Only(ctx)
	if err != nil {
		if ent.IsNotFound(err) {
			return nil, ErrPersonalityNotFound
		}
		d.logger.Error(i18n.T1("query.failed", "Entity", "personality"), zap.Error(err))
		return nil, err
	}
	return p, nil
}
