package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	agenttools "github.com/theimaginaryfoundation/what-iff/internal/agent/tools"
	"github.com/theimaginaryfoundation/what-iff/internal/datastore"
	"github.com/theimaginaryfoundation/what-iff/internal/models"
)

// The person keeps or discards generate_expressions' candidates on the chat card, after the turn
// that made them has ended. So the agent learns what they chose, a generate_expressions result
// carried into a later turn (formatPersistedToolResult) is replaced with where each candidate
// stands now: kept (as which expression), discarded, or not decided yet. It is read fresh on every
// build, so a choice made on the card, in the Generate modal or on the personality page all show.

// expressionStateLookup is what the replay reads.
type expressionStateLookup interface {
	ListPersonalityExpressions(ctx context.Context, userID, personalityID uuid.UUID) ([]models.PersonalityExpression, error)
	GetFileAttachment(ctx context.Context, userID, id uuid.UUID) (*models.FileAttachment, error)
	GetJob(ctx context.Context, userID, id uuid.UUID) (*models.Job, error)
}

// withExpressionCandidateStates returns turns with each generate_expressions result replaced by its
// candidates' current state. Turns without one are returned as they are; the others are copies, so
// the loaded history is not changed. A result whose state can't be read keeps its stored text.
func withExpressionCandidateStates(ctx context.Context, lookup expressionStateLookup, userID uuid.UUID, turns []*models.ChatMessage) []*models.ChatMessage {
	if lookup == nil {
		return turns
	}
	var out []*models.ChatMessage
	slots := map[uuid.UUID]map[uuid.UUID]string{} // personality → image id → expression key
	for i, msg := range turns {
		if msg == nil {
			continue
		}
		var calls []*models.ToolCall
		for j, tc := range msg.ToolCalls {
			if tc == nil || tc.ToolName != agenttools.GenerateExpressionsToolSpec.Name || strings.TrimSpace(tc.ToolOutput) == "" {
				continue
			}
			replay, ok := expressionCandidatesReplay(ctx, lookup, userID, tc.ToolOutput, slots)
			if !ok {
				continue
			}
			if calls == nil {
				calls = append([]*models.ToolCall(nil), msg.ToolCalls...)
			}
			cp := *tc
			cp.ToolOutput = replay
			calls[j] = &cp
		}
		if calls == nil {
			continue
		}
		if out == nil {
			out = append([]*models.ChatMessage(nil), turns...)
		}
		cp := *msg
		cp.ToolCalls = calls
		out[i] = &cp
	}
	if out == nil {
		return turns
	}
	return out
}

// expressionCandidatesReplay renders one generate_expressions result as its candidates stand now.
// ok is false when there is nothing better to say than the stored result (a refusal, a failure, or
// state that can't be read).
func expressionCandidatesReplay(ctx context.Context, lookup expressionStateLookup, userID uuid.UUID, output string, slots map[uuid.UUID]map[uuid.UUID]string) (string, bool) {
	var res generateExpressionsResult
	if json.Unmarshal([]byte(output), &res) != nil {
		return "", false
	}
	personalityID, err := uuid.Parse(res.PersonalityID)
	if err != nil {
		return "", false
	}
	who := firstNonEmpty(res.PersonalityName, "the personality")

	var candidates []ExpressionCandidate
	switch res.Status {
	case "ready":
		for _, c := range res.Candidates {
			candidates = append(candidates, ExpressionCandidate{ExpressionKey: c.Expression, ImageID: c.CandidateID})
		}
	case "pending":
		jobID, err := uuid.Parse(res.JobID)
		if err != nil {
			return "", false
		}
		j, err := lookup.GetJob(ctx, userID, jobID)
		if err != nil || j == nil {
			return "", false
		}
		switch j.Status {
		case models.JobStatusComplete:
			p, ok := ParseExpressionCandidatesProgress(j.Progress)
			if !ok {
				return "", false
			}
			candidates = p.Candidates
		case models.JobStatusFailed, models.JobStatusCancelled:
			return fmt.Sprintf("generate_expressions for %s failed in the background; nothing was made and no credits were charged.", who), true
		default:
			return fmt.Sprintf("generate_expressions for %s is still generating; the portraits will show on the card in the chat.", who), true
		}
	default:
		return "", false
	}
	if len(candidates) == 0 {
		return "", false
	}

	assigned, ok := slots[personalityID]
	if !ok {
		rows, err := lookup.ListPersonalityExpressions(ctx, userID, personalityID)
		if err != nil {
			return "", false
		}
		assigned = map[uuid.UUID]string{}
		for _, r := range rows {
			if r.ImageID != nil {
				assigned[*r.ImageID] = r.ExpressionKey
			}
		}
		slots[personalityID] = assigned
	}

	var kept, discarded, open []string
	for _, c := range candidates {
		name := humanizeExpressionKey(c.ExpressionKey)
		if key, ok := assigned[c.ImageID]; ok {
			if key != c.ExpressionKey {
				name += " (as " + humanizeExpressionKey(key) + ")"
			}
			kept = append(kept, name)
			continue
		}
		att, err := lookup.GetFileAttachment(ctx, userID, c.ImageID)
		switch {
		case errors.Is(err, datastore.ErrFileAttachmentNotFound) || (err == nil && att == nil):
			discarded = append(discarded, name)
		case err != nil:
			return "", false
		default:
			open = append(open, name)
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "generate_expressions made %d expression portrait(s) for %s. Where they stand now:", len(candidates), who)
	for _, part := range []struct {
		label string
		names []string
	}{{"kept", kept}, {"discarded", discarded}, {"not decided yet (still on the card in the chat)", open}} {
		if len(part.names) > 0 {
			fmt.Fprintf(&b, "\n- %s: %s", part.label, strings.Join(part.names, ", "))
		}
	}
	if len(open) > 0 {
		b.WriteString("\nThe user decides on the card; don't ask them which to keep.")
	}
	return b.String(), true
}
