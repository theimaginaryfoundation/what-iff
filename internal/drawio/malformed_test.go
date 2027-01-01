package drawio

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// diagramOf is a one-page diagram with the reserved cells and cells.
func diagramOf(cells string) []byte {
	return []byte(`<mxfile><diagram name="P"><mxGraphModel><root><mxCell id="0"/><mxCell id="1" parent="0"/>` +
		cells + `</root></mxGraphModel></diagram></mxfile>`)
}

func vertex(id, parent string) string {
	return `<mxCell id="` + id + `" value="` + id + `" vertex="1" parent="` + parent + `"/>`
}

// chainOf is a diagram of n shapes, each in the one before it.
func chainOf(n int) []byte {
	var b strings.Builder
	parent := "1"
	for i := range n {
		id := fmt.Sprintf("c%d", i)
		b.WriteString(vertex(id, parent))
		parent = id
	}
	return diagramOf(b.String())
}

// within fails the test when fn has not returned in time.
func within(t *testing.T, limit time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("not done after %s", limit)
	}
}

func TestOutlineWritesEachCellOnce(t *testing.T) {
	for name, tc := range map[string]struct{ cells, want string }{
		"no id":                      {`<mxCell value="lost" vertex="1" parent="1"/>` + vertex("a", "1"), "  - [] vertex \"lost\"\n  - [a] vertex \"a\"\n"},
		"no id and no parent":        {`<mxCell vertex="1"/>`, "  - [] vertex\n"},
		"an id used in itself":       {vertex("a", "1") + vertex("a", "a"), "  - [a] vertex \"a\"\n    - [a] vertex \"a\"\n"},
		"the first of two has kids":  {vertex("a", "1") + vertex("a", "1") + vertex("b", "a"), "  - [a] vertex \"a\"\n    - [b] vertex \"b\"\n  - [a] vertex \"a\"\n"},
		"its own parent":             {vertex("a", "a"), "  - [a] vertex \"a\"\n"},
		"two cells in each other":    {vertex("a", "b") + vertex("b", "a") + vertex("c", "b"), "  - [a] vertex \"a\"\n    - [b] vertex \"b\"\n      - [c] vertex \"c\"\n"},
		"a parent that is not there": {vertex("a", "gone"), "  - [a] vertex \"a\"\n"},
		"a connector's label is left out": {vertex("a", "1") + `<mxCell id="e" edge="1" parent="1" source="a" target="a"><mxGeometry relative="1" as="geometry"/></mxCell>` + vertex("l", "e") + vertex("m", "l"),
			"  - [a] vertex \"a\"\n  - [e] a \"a\" -> a \"a\"\n"},
	} {
		t.Run(name, func(t *testing.T) {
			pages, err := List(diagramOf(tc.cells))
			require.NoError(t, err)
			require.Equal(t, "Page 1 \"P\":\n"+tc.want, Outline(pages))
		})
	}
}

func TestOutlineOfADeepDiagramStaysSmall(t *testing.T) {
	in := chainOf(20_000)
	pages, err := List(in)
	require.NoError(t, err)
	outline := Outline(pages)
	require.Equal(t, 20_001, strings.Count(outline, "\n"))
	require.Less(t, len(outline), 4*len(in))
}

func TestChangesToADiagramWhoseParentsLoop(t *testing.T) {
	in := diagramOf(vertex("a", "b") + vertex("b", "a") + vertex("c", "1"))
	for _, ends := range [][2]string{{"a", "c"}, {"c", "a"}, {"a", "b"}} {
		within(t, 10*time.Second, func() {
			out, id, err := AddEdge(in, "", NewEdge{Source: ends[0], Target: ends[1]})
			if err != nil {
				t.Errorf("%v: %v", ends, err)
				return
			}
			if !strings.Contains(string(out), `<mxCell id="`+id+`"`) || !strings.Contains(string(out), `edge="1" parent="1"`) {
				t.Errorf("%v: %s", ends, out)
			}
		})
	}
	within(t, 10*time.Second, func() {
		_, removed, err := Delete(in, "", "a")
		if err != nil || len(removed) != 2 {
			t.Errorf("removed %v: %v", removed, err)
		}
	})
	problems, err := Validate(diagramOf(vertex("a", "b") + vertex("b", "a") + vertex("c", "b") + vertex("d", "1") + vertex("e", "e")))
	require.NoError(t, err)
	var looping []string
	for _, p := range problems {
		if p.Message == "the cell's parents loop" {
			looping = append(looping, p.ID)
		}
	}
	require.Equal(t, []string{"a", "b", "c", "e"}, looping, "the cells of a loop, and what is in them")
}

func TestDeleteAContainerHoldingACellWithoutAnID(t *testing.T) {
	loose := `<mxCell id="loose" edge="1" parent="1"><mxGeometry relative="1" as="geometry"/></mxCell>`
	in := diagramOf(vertex("box", "1") + `<mxCell vertex="1" parent="box"/>` + `<mxCell value="other" vertex="1" parent="1"/>` + loose)
	out, removed, err := Delete(in, "", "box")
	require.NoError(t, err)
	require.Equal(t, []string{"box"}, removed)
	require.Equal(t, string(diagramOf(`<mxCell value="other" vertex="1" parent="1"/>`+loose)), string(out),
		"only what was in the container goes: not the other cell without an id, nor a connector with loose ends")
}

func TestDeepDiagramsAreQuickToCheckAndChange(t *testing.T) {
	in := chainOf(20_000)
	within(t, 10*time.Second, func() {
		if problems, err := Validate(in); err != nil || len(problems) > 0 {
			t.Errorf("%v %v", problems, err)
		}
		if _, removed, err := Delete(in, "", "c0"); err != nil || len(removed) != 20_000 {
			t.Errorf("removed %d: %v", len(removed), err)
		}
		if _, _, err := AddEdge(in, "", NewEdge{Source: "c19999", Target: "c19998"}); err != nil {
			t.Error(err)
		}
	})
}

// FuzzDiagram checks that every operation on any cells ends soon, without a panic, and leaves a
// file that can be read again.
func FuzzDiagram(f *testing.F) {
	f.Add(vertex("a", "1") + vertex("b", "a"))
	f.Add(vertex("a", "b") + vertex("b", "a"))
	f.Add(vertex("a", "1") + vertex("a", "a"))
	f.Add(`<mxCell vertex="1" parent="1"/>` + vertex("x", ""))
	f.Add(`<object id="o" label="l"><mxCell edge="1" parent="1" source="o" target="o"/></object>` + vertex("l", "o"))
	f.Add(`<mxCell id='q' style="swimlane;startSize=x" vertex="1" parent="1"><mxGeometry width="NaN" as="geometry"/></mxCell>`)
	f.Fuzz(func(t *testing.T, cells string) {
		in := diagramOf(cells)
		start := time.Now()
		pages, err := List(in)
		if err != nil {
			return
		}
		Outline(pages)
		if _, err := Validate(in); err != nil {
			t.Fatalf("listed but not validated: %v", err)
		}
		var ids []string
		for _, e := range pages[0].Elements {
			if len(ids) < 3 {
				ids = append(ids, e.ID)
			}
		}
		check := func(out []byte, err error) {
			if err != nil {
				return
			}
			if _, err := List(out); err != nil {
				t.Fatalf("changed into a file that cannot be read: %v\n%s", err, out)
			}
		}
		for _, id := range ids {
			out, _, err := AddEdge(in, "", NewEdge{Source: ids[0], Target: id})
			check(out, err)
			out, _, err = AddCell(in, "", NewCell{Parent: id, Label: "new"})
			check(out, err)
			check(SetLabel(in, "", id, "<&>\n"))
			check(SetStyle(in, "", id, "rounded=1", false))
			out, _, err = Delete(in, "", id)
			check(out, err)
		}
		if d := time.Since(start); d > 10*time.Second {
			t.Fatalf("took %s", d)
		}
	})
}
