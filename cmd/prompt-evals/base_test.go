package main

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// toyRepo is a git repository with a one-file stand-in for this tool. renderBase must find the base's
// code under the head's tool, so the toy tool prints a constant of the "live" package.
type toyRepo struct {
	t   *testing.T
	dir string
}

func newToyRepo(t *testing.T) toyRepo {
	t.Helper()
	for _, name := range []string{"git", "go"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Skipf("no %s", name)
		}
	}
	t.Setenv("GOFLAGS", "") // the toy has its own go.mod
	t.Setenv("GOWORK", "off")
	r := toyRepo{t, t.TempDir()}
	r.git("init", "-q", "-b", "main")
	r.write("go.mod", "module toy\n\ngo 1.21\n")
	r.write("ent/doc.go", "package ent\n")
	return r
}

func (r toyRepo) git(args ...string) {
	r.t.Helper()
	args = append([]string{"-c", "user.name=t", "-c", "user.email=t@example.test", "-c", "core.autocrlf=false"}, args...)
	_, err := command(context.Background(), r.dir, "git", args...)
	require.NoError(r.t, err)
}

func (r toyRepo) write(path, text string) {
	r.t.Helper()
	require.NoError(r.t, writeFile(filepath.Join(r.dir, path), []byte(text)))
}

func (r toyRepo) commit() {
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "x")
}

// tool is a main.go that writes a request file naming itself and the expression.
func (r toyRepo) tool(name, expression string) {
	r.write("cmd/prompt-evals/main.go", `package main

import (
	"os"
	"toy/live"
)

func main() {
	for i, a := range os.Args {
		if a == "-out" {
			_ = os.WriteFile(os.Args[i+1], []byte("{\"note\":\"`+name+`\",\"default_model\":\"" + `+expression+` + "\",\"cases\":[]}"), 0o644)
		}
	}
}
`)
	r.write("internal/evalkit/kit.go", "package evalkit\n")
}

func (r toyRepo) base() *RequestFile {
	r.t.Helper()
	out := filepath.Join(r.t.TempDir(), "base.json")
	require.NoError(r.t, renderBase(context.Background(), baseOptions{Repo: r.dir, Ref: "main", Fixtures: "fixtures", Out: out}))
	file, err := readRequests(out)
	require.NoError(r.t, err)
	trees, err := command(context.Background(), r.dir, "git", "worktree", "list", "--porcelain")
	require.NoError(r.t, err)
	assert.NotContains(r.t, trees, "prompt-evals-base-", "the checkout is removed")
	return file
}

func TestRenderBase_HeadToolOnBaseCode(t *testing.T) {
	r := newToyRepo(t)
	r.write("live/live.go", "package live\n\nconst Prompt = \"old\"\n")
	r.tool("base tool", "live.Prompt")
	r.commit()
	r.git("checkout", "-q", "-b", "feature")
	r.write("live/live.go", "package live\n\nconst Prompt = \"new\"\n")
	r.tool("head tool", "live.Prompt")
	r.commit()
	file := r.base()
	assert.Equal(t, "head tool", file.Note)
	assert.Equal(t, "old", file.DefaultModel, "the base's code")
}

func TestRenderBase_FallsBackToTheBasesTool(t *testing.T) {
	r := newToyRepo(t)
	r.write("live/live.go", "package live\n\nconst Prompt = \"old\"\n")
	r.tool("base tool", "live.Prompt")
	r.commit()
	r.git("checkout", "-q", "-b", "feature")
	r.write("live/live.go", "package live\n\nconst Prompt, Extra = \"new\", \"x\"\n")
	r.tool("head tool", "live.Extra")
	r.commit()
	file := r.base()
	assert.Equal(t, "base tool", file.Note)
	assert.Equal(t, "old", file.DefaultModel)
}

func TestRenderBase_NoToolOnTheBase(t *testing.T) {
	r := newToyRepo(t)
	r.write("live/live.go", "package live\n\nconst Prompt = \"old\"\n")
	r.commit()
	r.git("checkout", "-q", "-b", "feature")
	r.write("live/live.go", "package live\n\nconst Prompt, Extra = \"new\", \"x\"\n")
	r.tool("head tool", "live.Extra")
	r.commit()
	assert.Contains(t, r.base().Missing, "older than this eval tool")
}

func TestRenderBase_UnknownRef(t *testing.T) {
	r := newToyRepo(t)
	r.commit()
	err := renderBase(context.Background(), baseOptions{Repo: r.dir, Ref: "nowhere", Out: filepath.Join(t.TempDir(), "x.json")})
	assert.ErrorContains(t, err, "no merge base")
}
