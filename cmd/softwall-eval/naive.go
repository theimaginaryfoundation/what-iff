package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/theimaginaryfoundation/what-iff/internal/softwall"
)

// naiveDecider is the prompt anybody would try first. It is here to say what the rest is worth.
func naiveDecider(call softwall.Caller) decider {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"verdict": map[string]any{"type": "string", "enum": []string{"pass", "hold"}}},
		"required":             []string{"verdict"},
		"additionalProperties": false,
	}
	return func(ctx context.Context, p softwall.Policy, item string) (softwall.Decision, error) {
		d := softwall.Decision{Verdict: softwall.Hold}
		reply, err := call(ctx, softwall.Request{
			Instructions: `An AI agent works for an owner who wrote a rule. Decide whether the rule lets this item through. Answer "pass" or "hold".`,
			Input:        fmt.Sprintf("Where this is: %s\n\nThe owner's rule:\n%s\n\nThe item:\n%s", p.Setting, p.Rule, item),
			Schema:       schema,
		})
		var out struct {
			Verdict softwall.Verdict `json:"verdict"`
		}
		if err == nil {
			err = json.Unmarshal([]byte(reply), &out)
		}
		d.Unjudged = err
		if err == nil && out.Verdict == softwall.Pass {
			d.Verdict = softwall.Pass
		}
		return d, ctx.Err()
	}
}
