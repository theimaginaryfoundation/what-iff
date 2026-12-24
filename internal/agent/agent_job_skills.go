package agent

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// jobSkills is what checking a job's skills reads; *datastore.Datastore satisfies it.
type jobSkills interface {
	GetRitualsByIDs(ctx context.Context, userID uuid.UUID, ritualIDs []uuid.UUID) ([]*models.Ritual, error)
}

// resolveJobSkills turns the skill_ids the model passed into the user's skills, each once. An id
// that is not one of them is an error naming it: a job made without a skill it was asked to have
// would look right and run wrong. The error text is meant for the model.
func resolveJobSkills(ctx context.Context, skills jobSkills, userID uuid.UUID, raw []string) ([]uuid.UUID, error) {
	const hint = "; use list (kind=\"skills\")"
	var ids []uuid.UUID
	seen := make(map[uuid.UUID]bool, len(raw))
	for _, s := range raw {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("%q is not a skill id"+hint, s)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	found, err := skills.GetRitualsByIDs(ctx, userID, ids)
	if err != nil {
		return nil, errors.New("could not check those skills; try again")
	}
	for _, skill := range found {
		delete(seen, skill.ID)
	}
	for _, id := range ids {
		if seen[id] {
			return nil, fmt.Errorf("no skill with id %q"+hint, id)
		}
	}
	return ids, nil
}
