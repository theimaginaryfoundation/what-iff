package tools

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
)

// ExpressionGridSize is how many portraits one generate_expressions call renders (one 3×3 grid).
const ExpressionGridSize = 9

// GenerateExpressionsToolDescription nudges the agent to ask before generating and before keeping.
const GenerateExpressionsToolDescription = `Generate expression portraits (avatar images for moods such as happy, sad, thinking) for the personality you speak as in this thread, so the user can pick which ones to keep.

One call renders one 3x3 grid: up to 9 expressions in a matching style. The portraits are candidates: they show in the chat as a card where the user can keep or discard each one, and nothing becomes an expression until it is kept.

Before you call it:
- Unless the user already named the expressions they want, ask them first, with ask_user when you have it (a multi-select question with likely expressions as options; they can add their own), otherwise in your reply.
- Each call costs image credits. Don't call it again to "improve" results unless the user asks.

Names are short labels ("happy", "in love", "smug"). If you pass fewer than 9, the rest of the grid is filled with common expressions the personality has no image for yet; those come back marked requested=false.

After it returns, the candidates are already on screen. Ask the user which ones to keep (ask_user with the candidates as options works well) rather than deciding yourself, then call keep_expressions with their choice. The user may also keep or discard directly on the card. Candidates nobody keeps are deleted after a few days.`

// KeepExpressionsToolDescription tells the agent to act on the user's choice, not its own.
const KeepExpressionsToolDescription = `Save expression candidates from generate_expressions as the personality's expressions, and discard the rest.

Only keep what the user chose: ask them which candidates to keep (ask_user when you have it) unless they already told you. Don't pick favourites on their behalf.

Each keep item maps a candidate_id to the expression name it should be saved as, usually the name it was generated for; a different name renames it. Keeping a name that already has an image replaces that image, so say so when you ask. Put the candidates the user turned down in discard to delete them; leave out any they haven't decided on.`

// GenerateExpressionsToolSpec is the agent's entry to the expression-candidates flow.
var GenerateExpressionsToolSpec = FunctionToolSpec{
	Name:        "generate_expressions",
	Description: GenerateExpressionsToolDescription,
	Properties: map[string]interface{}{
		"expressions": map[string]interface{}{
			"type":        "array",
			"description": "1 to 9 expression names, e.g. [\"happy\", \"in love\", \"smug\"]. Ask the user which they want unless they said.",
			"items":       map[string]interface{}{"type": "string"},
		},
		"reference_image_id": map[string]interface{}{
			"type":        "string",
			"description": "Optional id of a gallery image to match the style and look of. Defaults to the personality's cover image.",
		},
	},
	Required: []string{"expressions"},
}

// KeepExpressionsToolSpec saves the candidates the user chose.
var KeepExpressionsToolSpec = FunctionToolSpec{
	Name:        "keep_expressions",
	Description: KeepExpressionsToolDescription,
	Properties: map[string]interface{}{
		"keep": map[string]interface{}{
			"type":        "array",
			"description": "The candidates the user chose to keep.",
			"items": map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"candidate_id": map[string]interface{}{
						"type":        "string",
						"description": "A candidate_id from generate_expressions.",
					},
					"expression": map[string]interface{}{
						"type":        "string",
						"description": "The expression name to save it as; omit to use the name it was generated for.",
					},
				},
				"required": []string{"candidate_id"},
			},
		},
		"discard": map[string]interface{}{
			"type":        "array",
			"description": "candidate_ids the user turned down; they are deleted.",
			"items":       map[string]interface{}{"type": "string"},
		},
	},
}

// expressionKeyPattern matches the personality handler's key rule (URL-safe, max 64).
var expressionKeyPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var (
	expressionKeyWhitespace = regexp.MustCompile(`\s+`)
	expressionKeyInvalid    = regexp.MustCompile(`[^a-z0-9_-]`)
	expressionKeyDashes     = regexp.MustCompile(`-{2,}`)
)

// ExpressionKeyFromName slugs a free-text expression name the way the web app does
// (expressionKeyFromName): "In Love!" → "in-love". Returns "" when nothing usable is left.
func ExpressionKeyFromName(name string) string {
	k := strings.ToLower(strings.TrimSpace(name))
	k = expressionKeyWhitespace.ReplaceAllString(k, "-")
	k = expressionKeyInvalid.ReplaceAllString(k, "")
	k = expressionKeyDashes.ReplaceAllString(k, "-")
	k = strings.TrimLeft(k, "-_")
	k = strings.TrimRight(k, "-")
	if len(k) > 64 {
		k = strings.TrimRight(k[:64], "-")
	}
	if !expressionKeyPattern.MatchString(k) {
		return ""
	}
	return k
}

// GenerateExpressionsArgs is generate_expressions' validated input.
type GenerateExpressionsArgs struct {
	// Keys are the requested expression keys (1..9, unique, in the order given).
	Keys             []string
	ReferenceImageID *uuid.UUID
}

// ParseGenerateExpressionsArgs validates generate_expressions input.
func ParseGenerateExpressionsArgs(raw []byte) (GenerateExpressionsArgs, error) {
	var in struct {
		Expressions      []string `json:"expressions"`
		ReferenceImageID string   `json:"reference_image_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return GenerateExpressionsArgs{}, fmt.Errorf("invalid generate_expressions arguments: %w", err)
	}
	if len(in.Expressions) == 0 {
		return GenerateExpressionsArgs{}, fmt.Errorf("expressions is required: name 1 to %d expressions (ask the user which they want)", ExpressionGridSize)
	}
	if len(in.Expressions) > ExpressionGridSize {
		return GenerateExpressionsArgs{}, fmt.Errorf("at most %d expressions per call (one 3x3 grid); got %d", ExpressionGridSize, len(in.Expressions))
	}
	out := GenerateExpressionsArgs{}
	seen := map[string]struct{}{}
	for _, name := range in.Expressions {
		key := ExpressionKeyFromName(name)
		if key == "" {
			return GenerateExpressionsArgs{}, fmt.Errorf("invalid expression name %q: use letters, digits, spaces, - or _", name)
		}
		if _, dup := seen[key]; dup {
			return GenerateExpressionsArgs{}, fmt.Errorf("expression %q is listed twice", name)
		}
		seen[key] = struct{}{}
		out.Keys = append(out.Keys, key)
	}
	if ref := strings.TrimSpace(in.ReferenceImageID); ref != "" {
		id, err := uuid.Parse(ref)
		if err != nil {
			return GenerateExpressionsArgs{}, fmt.Errorf("invalid reference_image_id %q: pass a gallery image id", ref)
		}
		out.ReferenceImageID = &id
	}
	return out, nil
}

// KeepExpressionItem is one candidate to keep; Key is "" to keep the name it was generated for.
type KeepExpressionItem struct {
	CandidateID uuid.UUID
	Key         string
}

// KeepExpressionsArgs is keep_expressions' validated input.
type KeepExpressionsArgs struct {
	Keep    []KeepExpressionItem
	Discard []uuid.UUID
}

// ParseKeepExpressionsArgs validates keep_expressions input: at least one candidate to keep or
// discard, none listed twice.
func ParseKeepExpressionsArgs(raw []byte) (KeepExpressionsArgs, error) {
	var in struct {
		Keep []struct {
			CandidateID string `json:"candidate_id"`
			Expression  string `json:"expression"`
		} `json:"keep"`
		Discard []string `json:"discard"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return KeepExpressionsArgs{}, fmt.Errorf("invalid keep_expressions arguments: %w", err)
	}
	out := KeepExpressionsArgs{}
	if len(in.Keep) == 0 && len(in.Discard) == 0 {
		return KeepExpressionsArgs{}, fmt.Errorf("nothing to do: list candidates in keep and/or discard")
	}
	seenIDs := map[uuid.UUID]struct{}{}
	seenKeys := map[string]struct{}{}
	for i, item := range in.Keep {
		id, err := uuid.Parse(strings.TrimSpace(item.CandidateID))
		if err != nil {
			return KeepExpressionsArgs{}, fmt.Errorf("keep[%d]: invalid candidate_id %q", i, item.CandidateID)
		}
		if _, dup := seenIDs[id]; dup {
			return KeepExpressionsArgs{}, fmt.Errorf("keep[%d]: candidate %s is listed twice", i, id)
		}
		seenIDs[id] = struct{}{}
		key := ""
		if strings.TrimSpace(item.Expression) != "" {
			if key = ExpressionKeyFromName(item.Expression); key == "" {
				return KeepExpressionsArgs{}, fmt.Errorf("keep[%d]: invalid expression name %q", i, item.Expression)
			}
			if _, dup := seenKeys[key]; dup {
				return KeepExpressionsArgs{}, fmt.Errorf("keep[%d]: two candidates are kept as %q; an expression has one image", i, key)
			}
			seenKeys[key] = struct{}{}
		}
		out.Keep = append(out.Keep, KeepExpressionItem{CandidateID: id, Key: key})
	}
	for i, raw := range in.Discard {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil {
			return KeepExpressionsArgs{}, fmt.Errorf("discard[%d]: invalid candidate_id %q", i, raw)
		}
		if _, dup := seenIDs[id]; dup {
			return KeepExpressionsArgs{}, fmt.Errorf("discard[%d]: candidate %s is listed twice (or both kept and discarded)", i, id)
		}
		seenIDs[id] = struct{}{}
		out.Discard = append(out.Discard, id)
	}
	return out, nil
}
