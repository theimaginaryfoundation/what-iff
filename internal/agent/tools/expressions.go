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

// GenerateExpressionsToolDescription nudges the agent to ask before generating, then leave the
// choosing to the chat card.
const GenerateExpressionsToolDescription = `Generate expression portraits (avatar images for moods such as happy, sad, thinking) for the personality you speak as in this thread, so the user can pick which ones to keep.

One call renders one 3x3 grid in a matching style and returns a portrait for each expression you name (1 to 9). A call costs the same however many you name, so when the user wants several, ask for them together.

Before you call it:
- Unless the user already named the expressions they want, ask them first, with ask_user when you have it (a multi-select question with likely expressions as options; they can add their own), otherwise in your reply.
- Each call costs image credits. Don't call it again to "improve" results unless the user asks.

Names are short labels ("happy", "in love", "smug").

After it returns, the portraits are on a card in the chat where the user keeps or discards each one and saves. That card is how they choose: don't ask them which to keep (no ask_user for it), and don't list the candidates back. Tell them briefly that the portraits are ready on the card. You see their thumbnails with the result, and on later turns you're told which the user kept or discarded. Portraits nobody keeps are deleted after a few days.

Only available while the user is here in the chat.`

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
