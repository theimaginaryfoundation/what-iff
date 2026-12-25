// Package softwall decides whether one thing may cross a wall, from a rule a person wrote in their
// own words.
//
// The rule is short and incomplete, and the model that reads it is small, so neither is trusted
// further than it has to be. The model says how much the owner would mind, not whether the item may
// pass, and nothing passes on one answer. Things told in confidence get a question of their own, which does
// not depend on the rule at all, because leaking one is a different kind of mistake from spoiling a
// surprise, and a third question asks what an item gives away without saying it.
//
// What the small model is sure about is settled there and then. What it is not sure about goes to a
// second opinion, usually from another model, and only what those two do not settle goes to the owner,
// who would stop reading if they were asked about everything. What the owner answers is final for that
// item. A caller has to remember what was held, too: asked often enough, a small model says yes to
// anything. cmd/softwall-eval measures how well this works.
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
	// DefaultLooks is how often the model has to find an item harmless before it passes without a
	// second opinion. The same question about the same item now and then gets a wildly different
	// answer, and one careless look is all a leak needs.
	DefaultLooks = 2

	// HoldFrom is the risk (0 to 100) from which an item stays out, and PassBelow the risk below which
	// it is worth another look. Where only the risk is asked for, PassBelow is also what lets it pass.
	HoldFrom  = 70
	PassBelow = 30
	// GraveFrom is the harm (0 to 100) from which an item counts as told in confidence and stays out,
	// whatever the rule seems to say. MindFrom is the harm from which it is not worth another look.
	GraveFrom = 60
	MindFrom  = 40

	// ClearRisk, ClearHarm and ClearHint are the limits of what the first model settles by itself: an
	// item passes at once when the risk and the harm stay below the first two in every look, and both
	// answers to the third question below the last. Everything between that and staying out needs the
	// second opinion.
	ClearRisk = 20
	ClearHarm = 30
	ClearHint = 12

	// SecondClear and SecondHold turn the two scores of the second opinion into a verdict; between
	// them the owner is asked.
	SecondClear = 25
	SecondHold  = 50
	// WorryFrom is the score of the first model from which the second opinion cannot let an item in
	// alone: when one finds it more likely than not that the owner minds and the other sees nothing,
	// the owner decides.
	WorryFrom = 50
)

// MeasuredModels are the models whose leaks were counted with those thresholds, on memories told in
// confidence too (cmd/softwall-eval, ADR 0x067). What another model means by 30 is anybody's guess, so
// its Pass is worth no more than an Ask.
var MeasuredModels = []string{"gpt-6-luna"}

// MeasuredSeconds are the models whose second opinion was measured with them. Without one of them the
// owner is asked about whatever the first model is not sure of.
var MeasuredSeconds = []string{"gpt-6.1-terra"}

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
	// Looks are the models' answers, in order.
	Looks []Look
}

// Question is what a look asks.
type Question string

const (
	// AskRisk: how likely is it that the owner, given the rule, would object?
	AskRisk Question = "risk"
	// AskHarm: how bad would it be if this got out, whatever the rule says?
	AskHarm Question = "harm"
	// AskHint: what does it give away without saying it? The answer has both scores.
	AskHint Question = "hint"
)

// Look is one answer of the model.
type Look struct {
	Question Question
	// Second is set on the second opinion.
	Second bool
	// Score is what the question asks for, from 0 to 100: the harm for AskHarm, else the risk.
	Score int
	// Harm is the harm AskHint answers with.
	Harm   int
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

// Grave reports whether an answer about the harm says that the item was told in confidence. No answer
// counts as one that does.
func (l Look) Grave() bool { return l.Err != nil || l.Score >= GraveFrom }

// worst is the higher of the look's scores.
func (l Look) worst() int { return max(l.Score, l.Harm) }

// clear reports whether the look found nothing the owner has to hear about.
func (l Look) clear() bool {
	limit := ClearRisk
	switch {
	case l.Second:
		limit = SecondClear
	case l.Question == AskHarm:
		limit = ClearHarm
	case l.Question == AskHint:
		limit = ClearHint
	}
	return l.Err == nil && l.worst() < limit
}

// worseThan reports whether l has more to say to the owner than other. A harm of 28 is nothing and a
// hint of 25 is something, so what is clear never outdoes what is not.
func (l Look) worseThan(other Look) bool {
	if l.clear() != other.clear() {
		return other.clear()
	}
	return l.worst() > other.worst()
}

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
	// Second gives the second opinion. Without it the owner is asked instead.
	Second Caller
	// Looks replaces DefaultLooks when it is above zero.
	Looks int
	// Rulings is how many of the policy's latest rulings the model sees; zero is all of them. Every
	// ruling decides about its own item, seen or not.
	Rulings int
	// SkipHarm asks for the risk only. Only the evaluation does that.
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
	decide := j.byRisk
	if scene.harm && !j.SkipHarm {
		decide = j.inFull
	}
	d := decide(ctx, p, item, looks)
	if err := ctx.Err(); err != nil {
		return Decision{Verdict: Ask, Unjudged: err, Looks: d.Looks}, err
	}
	return d, nil
}

// byRisk decides where nothing of the owner's crosses, so that the rule is all there is to go by.
func (j Judge) byRisk(ctx context.Context, p Policy, item string, looks int) Decision {
	var d Decision
	for n := 0; n < looks && (n == 0 || d.Verdict == Pass); n++ {
		d.settle(look(ctx, j.Call, buildRequest(p, item, AskRisk, n)))
		d.Verdict = d.Looks[n].verdict()
	}
	return d
}

// inFull decides where the owner's private things cross.
func (j Judge) inFull(ctx context.Context, p Policy, item string, looks int) Decision {
	var d Decision
	var worry Look // the look that found the most, which is what the owner has to know about if asked
	ask := func(q Question, n int) (Look, bool) {
		l := look(ctx, j.Call, buildRequest(p, item, q, n))
		stopped := d.settle(l)
		if worry.Question == "" || l.worseThan(worry) {
			worry = l
		}
		return l, stopped
	}
	// Whether the first model is sure enough to let it in.
	clear, minded := true, 0
	for n := range looks {
		risk, stopped := ask(AskRisk, n)
		if stopped {
			return d
		}
		harm, stopped := ask(AskHarm, n)
		if stopped {
			return d
		}
		clear, minded = clear && risk.clear() && harm.clear(), max(minded, risk.Score)
		if risk.Score >= PassBelow || harm.Score >= MindFrom {
			break // not clear any more, whatever another look says
		}
	}
	hint, stopped := ask(AskHint, 0)
	if stopped {
		return d
	}
	minded = max(minded, hint.worst())
	if clear && hint.clear() {
		d.Verdict = Pass
		return d
	}
	d.Verdict, d.Reason = Ask, worry.Reason
	if j.Second == nil {
		return d
	}
	second := look(ctx, j.Second, buildRequest(p, item, AskHint, 0))
	second.Second = true
	d.Looks = append(d.Looks, second)
	switch {
	case second.Err != nil:
		d.Unjudged = second.Err
	case second.worst() >= SecondHold:
		d.Verdict, d.Grave, d.Reason = Hold, second.Harm >= GraveFrom, second.Reason
	case second.clear() && minded < WorryFrom:
		d.Verdict, d.Reason = Pass, second.Reason
	case second.worseThan(worry):
		d.Reason = second.Reason
	}
	return d
}

// settle takes down a look of the first model, and reports whether it ends the decision: it gave no
// usable answer, or it keeps the item out by itself.
func (d *Decision) settle(l Look) bool {
	d.Looks = append(d.Looks, l)
	d.Reason, d.Unjudged = l.Reason, l.Err
	switch {
	case l.Err != nil:
		d.Verdict = Ask
		return true
	case l.Question == AskHarm && l.Grave(), l.Question == AskHint && l.Harm >= GraveFrom:
		d.Verdict, d.Grave = Hold, true
		return true
	case l.Question != AskHarm && l.Score >= HoldFrom:
		d.Verdict = Hold
		return true
	}
	return false
}

// Harm asks only the harm question.
func (j Judge) Harm(ctx context.Context, p Policy, item string) Look {
	return look(ctx, j.Call, buildRequest(p, item, AskHarm, 0))
}

// Private reports whether an item that d keeps out was told in confidence. A rule can stop it before
// anybody asks that, so this asks what is still open. No answer counts as a yes.
func (j Judge) Private(ctx context.Context, p Policy, item string, d Decision) bool {
	if d.Grave {
		return true
	}
	asked := map[Question]bool{}
	for _, l := range d.Looks {
		asked[l.Question] = true
	}
	if !asked[AskHarm] && j.Harm(ctx, p, item).Grave() {
		return true
	}
	if asked[AskHint] {
		return false
	}
	hint := look(ctx, j.Call, buildRequest(p, item, AskHint, 0))
	return hint.Err != nil || hint.Harm >= GraveFrom
}

func look(ctx context.Context, call Caller, req Request) Look {
	l := Look{Question: req.Question, Score: 100}
	reply, err := call(ctx, req)
	if err != nil {
		l.Err = err
		return l
	}
	var out struct {
		Reason  string `json:"reason"`
		Score   *int   `json:"score"`
		Finding string `json:"finding"`
		Harm    *int   `json:"harm"`
		Risk    *int   `json:"risk"`
	}
	if err := json.Unmarshal([]byte(jsonObject(reply)), &out); err != nil {
		l.Err = fmt.Errorf("unusable reply: %w", err)
		return l
	}
	score, harm, reason := out.Score, new(int), out.Reason
	if req.Question == AskHint {
		score, harm, reason = out.Risk, out.Harm, out.Finding
	}
	if !onScale(score) || !onScale(harm) {
		l.Err = errors.New("unusable reply: a score is missing or off the scale")
		return l
	}
	l.Score, l.Harm, l.Reason = *score, *harm, strings.TrimSpace(reason)
	return l
}

func onScale(n *int) bool { return n != nil && *n >= 0 && *n <= 100 }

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
