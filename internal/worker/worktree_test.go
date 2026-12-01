package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commit(t *testing.T, dir, msg string) string {
	t.Helper()
	run(t, dir, "git", "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", msg)
	return run(t, dir, "git", "rev-parse", "HEAD")
}

func setup(t *testing.T) (Worktrees, string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	upstream := filepath.Join(root, "upstream")
	checkout := filepath.Join(root, "checkout")
	run(t, root, "git", "init", "-q", "--bare", "-b", "main", origin)
	run(t, root, "git", "clone", "-q", origin, upstream)
	commit(t, upstream, "one")
	run(t, upstream, "git", "push", "-q", "origin", "HEAD:main")
	run(t, root, "git", "clone", "-q", origin, checkout)
	head := commit(t, upstream, "two")
	run(t, upstream, "git", "push", "-q", "origin", "HEAD:main")
	return Worktrees{Checkout: checkout, Branch: "main"}, head
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func TestCreateFetchesAndReplacesLeftover(t *testing.T) {
	w, head := setup(t)
	ctx := context.Background()
	path, _, err := w.Create(ctx, "issue-1", Spec{})
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %s, want %s", got, head)
	}
	if err := os.WriteFile(filepath.Join(path, "stale"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	path, _, err = w.Create(ctx, "issue-1", Spec{})
	if err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Join(path, "stale")) {
		t.Error("leftover worktree was not replaced")
	}
	if err := w.Remove(ctx, "issue-1"); err != nil {
		t.Fatal(err)
	}
	if exists(path) {
		t.Error("worktree not removed")
	}
	if got := run(t, w.Checkout, "git", "worktree", "list"); strings.Contains(got, "issue-1") {
		t.Errorf("worktree still registered:\n%s", got)
	}
}

func TestGCRemovesOnlyOrphansUnderRatchet(t *testing.T) {
	w, _ := setup(t)
	ctx := context.Background()
	orphan, _, err := w.Create(ctx, "issue-1", Spec{})
	if err != nil {
		t.Fatal(err)
	}
	live, _, err := w.Create(ctx, "pr-2", Spec{Detach: "main"})
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside")
	run(t, w.Checkout, "git", "worktree", "add", "-q", "--detach", outside)
	unregistered := filepath.Join(w.dir(), "stack-3")
	if err := os.MkdirAll(unregistered, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := w.GC(ctx, []string{"pr-2"}); err != nil {
		t.Fatal(err)
	}
	if exists(orphan) || exists(unregistered) {
		t.Error("orphan worktree kept")
	}
	if !exists(live) || !exists(outside) {
		t.Error("running or outside worktree removed")
	}
	list := run(t, w.Checkout, "git", "worktree", "list")
	if strings.Contains(list, "issue-1") || !strings.Contains(list, "pr-2") || !strings.Contains(list, outside) {
		t.Errorf("worktree list:\n%s", list)
	}
}

func TestCreateExcludesRatchetDir(t *testing.T) {
	for name, spec := range map[string]Spec{
		"clone":    {},
		"worktree": {Branch: "claude/issue-1-thing"},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			path, _, err := w.Create(context.Background(), "issue-1", spec)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(path, ".ratchet"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(path, ".ratchet", "out.json"), []byte("{}"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got := run(t, path, "git", "status", "--porcelain"); got != "" {
				t.Errorf("status:\n%s", got)
			}
		})
	}
}

func TestCreateStackRebasesOntoFreshDefault(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")

	dir := t.TempDir()
	gh := `#!/bin/sh
if [ "$1" = stack ] && [ "$2" = rebase ]; then
	git merge-base --is-ancestor main feat ||
		git -c user.name=t -c user.email=t@t rebase main feat >/dev/null 2>&1 || exit 1
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	path, conflicts, err := w.Create(context.Background(), "update-1", Spec{Head: "feat", Base: "main", Stack: []string{"feat"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := run(t, path, "git", "rev-parse", "main"); got != head {
		t.Errorf("main in stack dir = %s, want %s (stale local default)", got, head)
	}
	if got := run(t, path, "git", "rev-parse", "feat~1"); got != head {
		t.Errorf("feat~1 = %s, want %s (not rebased onto fresh default)", got, head)
	}
	if got, want := run(t, w.Checkout, "git", "rev-parse", "main"), run(t, w.Checkout, "git", "rev-parse", "origin/main~1"); got != want {
		t.Errorf("checkout main = %s, want %s (checked-out branch moved)", got, want)
	}
	if got := run(t, w.Checkout, "git", "status", "--porcelain"); got != "" {
		t.Errorf("checkout status:\n%s", got)
	}
}

func TestCreateNewBranch(t *testing.T) {
	w, head := setup(t)
	path, conflicts, err := w.Create(context.Background(), "issue-1", Spec{Branch: "claude/issue-1-thing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := run(t, path, "git", "branch", "--show-current"); got != "claude/issue-1-thing" {
		t.Errorf("branch = %s", got)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %s, want %s", got, head)
	}
}

func TestCreateResumesExistingBranch(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "claude/issue-1-thing", "main~1")
	if err := os.WriteFile(filepath.Join(up, "leftover.go"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, up, "git", "add", ".")
	commit(t, up, "leftover")
	run(t, up, "git", "push", "-q", "origin", "claude/issue-1-thing")

	path, conflicts, err := w.Create(context.Background(), "issue-1", Spec{Branch: "claude/issue-1-thing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := run(t, path, "git", "branch", "--show-current"); got != "claude/issue-1-thing" {
		t.Errorf("branch = %s", got)
	}
	if got := run(t, path, "git", "log", "-1", "--format=%s"); got != "leftover" {
		t.Errorf("subject = %q, want leftover", got)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD~1"); got != head {
		t.Errorf("HEAD~1 = %s, want %s (not rebased onto main)", got, head)
	}
}

func upstreamOf(w Worktrees) string {
	return filepath.Join(filepath.Dir(w.Checkout), "upstream")
}

func TestCreateDetachesAtRef(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	head := commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")

	path, conflicts, err := w.Create(context.Background(), "pr-1", Spec{Detach: "feat"})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %s, want %s (not detached at feat, not rebased)", got, head)
	}
	if got := run(t, path, "git", "branch", "--show-current"); got != "" {
		t.Errorf("branch = %q, want detached", got)
	}
}

func TestCreateRebasesPRBranch(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	if err := os.WriteFile(filepath.Join(up, "feat.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, up, "git", "add", ".")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")

	path, conflicts, err := w.Create(context.Background(), "pr-1", Spec{Head: "feat", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := run(t, path, "git", "branch", "--show-current"); got != "feat" {
		t.Errorf("branch = %s", got)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD~1"); got != head {
		t.Errorf("HEAD~1 = %s, want %s (not rebased onto main)", got, head)
	}
}

func TestCreateLeavesRebaseConflict(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(up, "file.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, up, "git", "add", ".")
	}
	write("main version\n")
	commit(t, up, "main change")
	run(t, up, "git", "push", "-q", "origin", "main")
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	write("feat version\n")
	commit(t, up, "feat change")
	run(t, up, "git", "push", "-q", "origin", "feat")

	path, conflicts, err := w.Create(context.Background(), "pr-1", Spec{Head: "feat", Base: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0] != "file.txt" {
		t.Fatalf("conflicts = %v, want [file.txt]", conflicts)
	}
	data, err := os.ReadFile(filepath.Join(path, "file.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "<<<<<<<") {
		t.Errorf("no conflict markers:\n%s", data)
	}
}
