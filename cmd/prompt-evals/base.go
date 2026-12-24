package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// toolDirs are laid over the base checkout, so that both sides are rendered by the same rigs from
// the same fixtures and only the live code differs.
var toolDirs = []string{"cmd/prompt-evals", "internal/evalkit"}

// baseOptions is what `base` renders and how.
type baseOptions struct {
	Repo     string // the head's checkout
	Ref      string
	Fixtures string
	Out      string
	Args     []string // passed on to `requests`: -api, -model, …
}

// renderBase writes the requests the base revision sends (the merge base of Ref and HEAD), by building
// this tool in a temporary checkout of it. In order:
//
//  1. the head's tool and fixtures over the base's code;
//  2. if that does not compile there (the head's rigs need code the base lacks), the base's own tool
//     on the head's fixtures;
//  3. if the base has no such tool, a file that says there is no baseline.
//
// Only a problem with the setup (no such ref, git or go failing) is an error.
func renderBase(ctx context.Context, o baseOptions) error {
	sha, err := command(ctx, o.Repo, "git", "merge-base", o.Ref, "HEAD")
	if err != nil {
		return fmt.Errorf("no merge base of %s and HEAD: %w", o.Ref, err)
	}
	sha = strings.TrimSpace(sha)
	tmp, err := os.MkdirTemp("", "prompt-evals-base-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	tree := filepath.Join(tmp, "tree")
	if _, err := command(ctx, o.Repo, "git", "worktree", "add", "--detach", tree, sha); err != nil {
		return err
	}
	defer func() {
		// Not ctx: the worktree goes even when the run was interrupted.
		_, _ = command(context.WithoutCancel(ctx), o.Repo, "git", "worktree", "remove", "--force", tree)
	}()
	if _, err := command(ctx, tree, "go", "generate", "./ent"); err != nil {
		return fmt.Errorf("generating the base's Ent code: %w", err)
	}

	hadTool := exists(filepath.Join(tree, toolDirs[0], "main.go"))
	for _, dir := range toolDirs {
		if err := replaceDir(filepath.Join(o.Repo, dir), filepath.Join(tree, dir)); err != nil {
			return err
		}
	}
	short := sha[:min(12, len(sha))]
	overlayErr := renderIn(ctx, o, tree, tmp, short, "")
	if overlayErr == nil {
		return nil
	}
	fmt.Fprintf(os.Stderr, "the head's rigs do not run on the base:\n%v\n", overlayErr)
	if !hadTool {
		return writeJSON(o.Out, RequestFile{Revision: short, Missing: "the base branch (" + short + ") is older than this eval tool, and its code does not have the request builders the rigs call"})
	}
	for _, dir := range toolDirs {
		if err := os.RemoveAll(filepath.Join(tree, dir)); err != nil {
			return err
		}
	}
	if _, err := command(ctx, tree, "git", append([]string{"checkout", "HEAD", "--"}, toolDirs...)...); err != nil {
		return err
	}
	err = renderIn(ctx, o, tree, tmp, short, "The base was rendered with its own rigs, since the new ones do not compile there: a change to a rig can look like a change to a prompt.")
	if err != nil {
		return writeJSON(o.Out, RequestFile{Revision: short, Missing: "neither the new rigs nor the base branch's own (" + short + ") run on the base branch's code"})
	}
	return nil
}

// renderIn builds the tool in tree and has it write o.Out.
func renderIn(ctx context.Context, o baseOptions, tree, tmp, revision, note string) error {
	bin := filepath.Join(tmp, "prompt-evals")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if _, err := command(ctx, tree, "go", "build", "-o", bin, "./cmd/prompt-evals"); err != nil {
		return err
	}
	args := append([]string{"requests", "-lenient", "-fixtures", o.Fixtures, "-out", o.Out, "-revision", revision, "-note", note}, o.Args...)
	_, err := command(ctx, tree, bin, args...)
	return err
}

// command runs a program in dir and returns its output. Its error holds the end of what it wrote to
// stderr.
func command(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			lines := strings.Split(strings.TrimSpace(string(exit.Stderr)), "\n")
			err = fmt.Errorf("%w\n%s", err, strings.Join(lines[max(0, len(lines)-15):], "\n"))
		}
		return "", fmt.Errorf("%s %s: %w", filepath.Base(name), args[0], err)
	}
	return string(out), nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// replaceDir makes to a copy of from.
func replaceDir(from, to string) error {
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.CopyFS(to, os.DirFS(from))
}
