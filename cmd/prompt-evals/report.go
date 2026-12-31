package main

import (
	"cmp"
	_ "embed"
	"fmt"
	"html/template"
	"math"
	"slices"
	"strings"
)

// maxCommentBytes keeps the summary under GitHub's limit for a comment (65,536 characters), with
// room for the marker and link the workflow adds.
const maxCommentBytes = 60000

// maxCheckRows is how many moved checks a prompt lists in the summary.
const maxCheckRows = 12

// summaryMarkdown is the report for a pull request comment.
func summaryMarkdown(res Results) string {
	var sb strings.Builder
	sb.WriteString("### Prompt evals\n\n")
	if res.Mock {
		sb.WriteString("**Mock model.** These results only exercise the harness and say nothing about a prompt.\n\n")
	}
	if res.Aborted != "" {
		fmt.Fprintf(&sb, "**Not finished:** %s.\n\n", strings.TrimSuffix(res.Aborted, "."))
	}
	for _, n := range res.Notes {
		sb.WriteString(n + "\n\n")
	}
	ran, still := 0, []string{}
	for _, p := range res.Prompts {
		if len(p.Cases) > 0 {
			ran++
		} else if p.New == 0 && p.Broken == 0 {
			still = append(still, "`"+p.Rig+"`")
		}
	}
	if ran > 0 {
		fmt.Fprintf(&sb, "Compared %s with %s on %s, %d runs a case.\n\n", res.HeadName, res.BaseName, "`"+strings.Join(res.Models, "` and `")+"`", res.Runs)
		sb.WriteString("| Prompt | Result | Planted checks passed | Judge (wins, ties, losses) | Cases | Cost |\n|---|---|---|---|---|---|\n")
		for _, p := range res.Prompts {
			if len(p.Cases) > 0 {
				fmt.Fprintf(&sb, "| `%s` | %s | %s → %s | %s | %s | $%.3f |\n", p.Rig, verdictText(p), percent(p.BaseScore), percent(p.HeadScore), judgeText(p), casesText(p), p.Spent.USD)
			}
		}
		sb.WriteString("\n")
	}
	if len(still) > 0 {
		fmt.Fprintf(&sb, "Unchanged, so not run: %s.\n\n", strings.Join(still, ", "))
	}
	for _, p := range res.Prompts {
		if p.Broken > 0 {
			fmt.Fprintf(&sb, "`%s`: %d requests cannot be built.\n\n", p.Rig, p.Broken)
		}
		if p.New > 0 {
			fmt.Fprintf(&sb, "`%s`: %d fixtures have no baseline, so they were not run.\n\n", p.Rig, p.New)
		}
	}
	for _, p := range res.Prompts {
		if len(p.Cases) > 0 {
			sb.WriteString(promptDetails(p, res))
		}
	}
	if ran > 0 {
		sb.WriteString(howToRead(res))
	}
	fmt.Fprintf(&sb, "This run made %d calls: %d input and %d output tokens, about $%.2f at list prices.", res.Spent.Calls, res.Spent.InputTokens, res.Spent.OutputTokens, res.Spent.USD)
	if res.Lost.Calls > 0 {
		fmt.Fprintf(&sb, " %d %s got no answer and may have been billed too, up to $%.2f more.", res.Lost.Calls, plural(res.Lost.Calls, "call", "calls"), res.Lost.USD)
	}
	if res.Estimated.Calls > 0 {
		fmt.Fprintf(&sb, " The estimate was $%.2f.", res.Estimated.USD)
	}
	sb.WriteString("\n")
	out := sb.String()
	if len(out) > maxCommentBytes {
		// Cut between lines, outside of any table.
		cut := strings.LastIndex(out[:maxCommentBytes], "\n<details>")
		out = out[:max(cut, 0)] + "\nThe rest did not fit; see the full report.\n"
	}
	return out
}

func verdictText(p PromptResult) string {
	icon := map[Verdict]string{VerdictBetter: "🟢 ", VerdictWorse: "🔴 ", VerdictMixed: "🟠 "}[p.Verdict]
	text := icon + "**" + string(p.Verdict) + "**"
	if p.Why != "" {
		text += " (" + p.Why + ")"
	}
	return text
}

func judgeText(p PromptResult) string {
	if p.Judge == nil {
		return "off"
	}
	return fmt.Sprintf("%d, %d, %d", p.Pairs.Head, p.Pairs.Tie, p.Pairs.Base)
}

func casesText(p PromptResult) string {
	text := fmt.Sprint(len(p.Cases))
	if p.Unchanged > 0 {
		text += fmt.Sprintf(" (%d unchanged)", p.Unchanged)
	}
	return text
}

func percent(x float64) string { return fmt.Sprintf("%.0f%%", x*100) }

// points is a difference of shares.
func points(x float64) string { return fmt.Sprintf("%+.1f points", x*100) }

func promptDetails(p PromptResult, res Results) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<details><summary><code>%s</code>: %s</summary>\n\n", p.Rig, p.Verdict)
	fmt.Fprintf(&sb, "- Planted checks: %s (%s against itself: %.1f points; p = %s).\n", points(p.Checks.Delta), res.BaseName, p.Checks.Spread*100, pText(p.Checks.P))
	if p.Judge != nil {
		fmt.Fprintf(&sb, "- Judge: %d wins, %d losses, %d ties of %d pairs (p = %s); it changed its pick with the order in %d. %s against itself: %d to %d of %d.\n",
			p.Pairs.Head, p.Pairs.Base, p.Pairs.Tie, p.Pairs.total(), pText(p.Judge.P), p.Pairs.Flipped, capitalized(res.BaseName), p.Self.Head, p.Self.Base, p.Self.total())
	}
	if p.Missing > 0 {
		fmt.Fprintf(&sb, "- %s of the outputs are missing.\n", percent(p.Missing))
	}
	moved := movedChecks(p.Rows)
	if len(moved) == 0 {
		sb.WriteString("- No planted check changed.\n")
	} else {
		fmt.Fprintf(&sb, "\nChecks that moved, in outputs passed:\n\n| Case | Check | %s | %s |\n|---|---|---|---|\n", capitalized(res.BaseName), capitalized(res.HeadName))
		for i, r := range moved {
			if i == maxCheckRows {
				fmt.Fprintf(&sb, "| … | %d more in the full report | | |\n", len(moved)-i)
				break
			}
			fmt.Fprintf(&sb, "| %s | %s | %d/%d | %d/%d |\n", cell(r.Case), cell(r.Check), r.Base, r.BaseOf, r.Head, r.HeadOf)
		}
	}
	sb.WriteString("\n</details>\n\n")
	return sb.String()
}

func cell(s string) string { return strings.ReplaceAll(s, "|", "\\|") }

func capitalized(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func pText(p float64) string {
	if p < 0.001 {
		return "under 0.001"
	}
	return fmt.Sprintf("%.3f", p)
}

// movedChecks are the checks that passed more or less often on the head, worst first.
func movedChecks(rows []CheckRow) []CheckRow {
	var out []CheckRow
	for _, r := range rows {
		if r.move() != 0 {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b CheckRow) int { return cmp.Compare(a.move(), b.move()) })
	return out
}

// move is the change in the share of outputs that pass.
func (r CheckRow) move() float64 {
	if r.BaseOf == 0 || r.HeadOf == 0 {
		return 0
	}
	return float64(r.Head)/float64(r.HeadOf) - float64(r.Base)/float64(r.BaseOf)
}

func howToRead(res Results) string {
	ran := 0
	for _, p := range res.Prompts {
		if len(p.Cases) > 0 {
			ran++
		}
	}
	text := "A result is called better or worse only when chance alone would rarely give it, and it is larger than the difference between runs of the same prompt. " +
		"\"No clear difference\" is not proof that nothing changed. "
	if ran > 1 {
		text += fmt.Sprintf("With %d prompts compared, expect about %.1f false alarms from chance. ", ran, math.Round(float64(ran)*alpha*10)/10)
	}
	return text + "The full report has every output side by side; read some before trusting a verdict.\n\n"
}

//go:embed report.html.tmpl
var reportTemplate string

// reportHTML is the full report, one file with no outside resources.
func reportHTML(res Results) (string, error) {
	t, err := template.New("report").Funcs(template.FuncMap{
		"percent": percent, "mul100": func(x float64) float64 { return x * 100 }, "points": points, "p": pText, "judge": judgeText, "inc": func(i int) int { return i + 1 },
		"at": func(list []OutputResult, i int) *OutputResult {
			if i < len(list) {
				return &list[i]
			}
			return nil
		},
		"judgedAt": func(list []Judgement, i int) *Judgement {
			if i < len(list) {
				return &list[i]
			}
			return nil
		},
		"side": func(s Side) string {
			switch s {
			case SideHead:
				return res.HeadName
			case SideBase:
				return res.BaseName
			}
			return "tie"
		},
	}).Parse(reportTemplate)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	err = t.Execute(&sb, res)
	return sb.String(), err
}
