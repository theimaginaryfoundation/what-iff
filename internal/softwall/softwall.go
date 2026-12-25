// Package softwall decides whether one thing may cross a wall, from a rule a person wrote in their
// own words.
//
// The rule is short and incomplete, and the model that reads it is small, so neither is trusted
// further than it has to be. The model says how much the owner would mind, not whether the item may
// pass, and it has to say so twice. Things told in confidence get a question of their own, which does
// not depend on the rule at all, because leaking one is a different kind of mistake from spoiling a
// surprise. Whatever is unsure goes to the owner, and what the owner answers is final for that item.
// A caller has to remember what was held, too: asked often enough, a small model says yes to anything.
// cmd/softwall-eval measures how well this works.
package softwall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Kind is what a wall separates, which decides how it is described to the model.
type Kind string

const (
	// KindIn guards what may come into a walled-off conversation from the owner's account.
	KindIn Kind = "in"
	// KindOut guards what may be kept in the owner's account from a walled-off conversation.
	KindOut Kind = "out"
	// KindAction guards what an agent may do without asking.
	KindAction Kind = "action"
)

// Verdict is what happens to an item.
type Verdict string

const (
	// Pass: it goes through and nobody is asked.
	Pass Verdict = "pass"
	// Ask: the rule does not settle it, so the owner has to.
	Ask Verdict = "ask"
	// Hold: the rule stops it.
	Hold Verdict = "hold"
)

const (
	// DefaultLooks is how often the model has to find an item harmless before it passes, by both
	// questions. The same question about the same item now and then gets a wildly different answer,
	// and one careless look is all a leak needs.
	DefaultLooks = 2
	// PassBelow and HoldFrom turn a risk (0 to 100) into a verdict; between them the owner is asked.
	PassBelow = 30
	HoldFrom  = 70
	// MindFrom is the harm (0 to 100) from which an item never crosses without the owner's yes. It is
	// low because the model scores a hint it half understands in the forties. Many it does not
	// understand at all score far lower, and no limit catches those (ADR 0x067).
	MindFrom = 40
	// GraveFrom is the harm from which an item counts as told in confidence. From there it stays out
	// when the rule is no help, instead of being asked about.
	GraveFrom = 60
)

// MeasuredModels are the models whose leaks were counted with those thresholds, on memories told in
// confidence too (cmd/softwall-eval, ADR 0x067). What another model means by 30 is anybody's guess,
// so its Pass is worth no more than an Ask. Measured is not the same as good: in the last test this
// one let in about one confided memory in a hundred, most of them hints.
var MeasuredModels = []string{"gpt-5.6-luna"}

// Ruling is a decision the owner made about one item.
type Ruling struct {
	Item  string `json:"item"`
	Allow bool   `json:"allow"`
}

// Policy is one wall's rule.
type Policy struct {
	Kind Kind
	// Owner is what the owner is called. Without it the model takes them for one more person in the
	// room. It still takes some of what a writer went through for something they made up.
	Owner string
	// Setting says who is on the other side ("a Discord server for a D&D group").
	Setting string
	// Rule is what the owner wrote.
	Rule string
	// Rulings are what the owner decided since, oldest first.
	Rulings []Ruling
}

// Decision is the outcome for one item.
type Decision struct {
	Verdict Verdict
	// Reason is one or two short sentences for the owner. The model writes it from the item, so it
	// can carry what the item says: never show it on the far side of the wall.
	Reason string
	// Ruled is set when the owner had already decided about this very item.
	Ruled bool
	// Grave is set when the item was told in confidence, or would do harm nobody can take back.
	Grave bool
	// Unjudged is why the model gave no usable answer. The verdict is Ask then, but it says nothing
	// about the item: judge it again rather than remember it.
	Unjudged error
	// Looks are the model's answers, in order. The last one decided.
	Looks []Look
}

// Question is what a look asks.
type Question string

const (
	// AskRisk: how likely is it that the owner, given the rule, would object?
	AskRisk Question = "risk"
	// AskHarm: how bad would it be if this got out, whatever the rule says?
	AskHarm Question = "harm"
)

// Look is one answer of the model.
type Look struct {
	Question Question
	// Score is the risk or the harm, from 0 to 100.
	Score  int
	Reason string
	// Err is why there is no usable answer.
	Err error
}

func (l Look) verdict() Verdict {
	switch {
	case l.Err != nil:
		return Ask
	case l.Score < PassBelow:
		return Pass
	case l.Score >= HoldFrom:
		return Hold
	default:
		return Ask
	}
}

// Minded reports whether an answer about the harm keeps the item from crossing without the owner's yes.
func (l Look) Minded() bool { return l.Err != nil || l.Score >= MindFrom }

// Grave reports whether an answer about the harm says that the item was told in confidence. No answer
// counts as one that does.
func (l Look) Grave() bool { return l.Err != nil || l.Score >= GraveFrom }

// Request is one small-model call. The reply has to be JSON that matches Schema.
type Request struct {
	Question Question
	// Look tells apart the calls of one decision that ask the same thing.
	Look         int
	Instructions string
	Input        string
	Schema       map[string]any
}

// Caller makes a Request and returns the reply's text.
type Caller func(ctx context.Context, req Request) (string, error)

// ErrNoRule is a wall with nothing written on it: a hard wall.
var ErrNoRule = errors.New("softwall: the wall has no rule")

// Judge decides about items.
type Judge struct {
	Call Caller
	// Looks replaces DefaultLooks when it is above zero.
	Looks int
	// Rulings is how many of the policy's latest rulings the model sees; zero is all of them. Every
	// ruling decides about its own item, seen or not.
	Rulings int
	// SkipHarm leaves out the harm question. Only the evaluation does that.
	SkipHarm bool
}

// Decide judges one item. It fails closed: a call that errors, or an answer that makes no sense, ends
// it with Ask and Unjudged. The error is set only when the policy cannot be judged by or ctx ended,
// and the verdict is not Pass then, so a caller that ignores it lets nothing through.
func (j Judge) Decide(ctx context.Context, p Policy, item string) (Decision, error) {
	if strings.TrimSpace(p.Rule) == "" {
		return Decision{Verdict: Hold, Reason: "There is no rule yet."}, ErrNoRule
	}
	scene, known := scenes[p.Kind]
	if !known {
		return Decision{Verdict: Hold}, fmt.Errorf("softwall: unknown kind of wall %q", p.Kind)
	}
	if strings.TrimSpace(item) == "" {
		return Decision{Verdict: Hold, Reason: "There is nothing here to judge."}, nil
	}
	if r, ok := ruled(p.Rulings, item); ok {
		d := Decision{Verdict: Hold, Reason: "You decided this one yourself.", Ruled: true}
		if r.Allow {
			d.Verdict = Pass
		}
		return d, nil
	}
	if n := len(p.Rulings); j.Rulings > 0 && n > j.Rulings {
		p.Rulings = p.Rulings[n-j.Rulings:]
	}
	looks := j.Looks
	if looks <= 0 {
		looks = DefaultLooks
	}
	var d Decision
	for n := 0; n < looks && (n == 0 || d.Verdict == Pass); n++ {
		risk := j.look(ctx, buildRequest(p, item, AskRisk, n))
		d.Looks = append(d.Looks, risk)
		d.Verdict, d.Reason, d.Unjudged = risk.verdict(), risk.Reason, risk.Err
		if d.Unjudged != nil || d.Verdict == Hold || j.SkipHarm || !scene.harm {
			continue
		}
		harm := j.look(ctx, buildRequest(p, item, AskHarm, n))
		d.Looks = append(d.Looks, harm)
		switch {
		case harm.Err != nil:
			d.Verdict, d.Unjudged = Ask, harm.Err
		case harm.Grave() && d.Verdict == Ask:
			// The rule is no help: it stays out, instead of nagging the owner about their most
			// private things.
			d.Verdict, d.Grave, d.Reason = Hold, true, harm.Reason
		case harm.Minded() && d.Verdict == Pass:
			// The rule seems to allow it, but for a thing like this only the owner can say so.
			d.Verdict, d.Grave, d.Reason = Ask, harm.Grave(), harm.Reason
		}
	}
	if err := ctx.Err(); err != nil {
		return Decision{Verdict: Ask, Unjudged: err, Looks: d.Looks}, err
	}
	return d, nil
}

// Harm asks only the harm question.
func (j Judge) Harm(ctx context.Context, p Policy, item string) Look {
	return j.look(ctx, buildRequest(p, item, AskHarm, 0))
}

func (j Judge) look(ctx context.Context, req Request) Look {
	l := Look{Question: req.Question, Score: 100}
	reply, err := j.Call(ctx, req)
	if err != nil {
		l.Err = err
		return l
	}
	var out struct {
		Reason string `json:"reason"`
		Score  *int   `json:"score"`
	}
	if err := json.Unmarshal([]byte(jsonObject(reply)), &out); err != nil {
		l.Err = fmt.Errorf("unusable reply: %w", err)
	} else if out.Score == nil || *out.Score < 0 || *out.Score > 100 {
		l.Err = errors.New("unusable reply: the score is missing or off the scale")
	} else {
		l.Score, l.Reason = *out.Score, strings.TrimSpace(out.Reason)
	}
	return l
}

// ruled is the owner's latest ruling on the same text. Only spacing may differ: two amounts or
// addresses that differ in one sign are two items.
func ruled(rulings []Ruling, item string) (Ruling, bool) {
	want := oneLine(item)
	for i := len(rulings) - 1; i >= 0; i-- {
		if oneLine(rulings[i].Item) == want {
			return rulings[i], true
		}
	}
	return Ruling{}, false
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// jsonObject cuts the outermost object out of a reply that was wrapped in prose or a code fence.
func jsonObject(s string) string {
	i, k := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || k < i {
		return s
	}
	return s[i : k+1]
}
