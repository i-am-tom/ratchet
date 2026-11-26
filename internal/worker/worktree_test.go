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
	path, err := w.Create(ctx, "issue-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := run(t, path, "git", "rev-parse", "HEAD"); got != head {
		t.Errorf("HEAD = %s, want %s", got, head)
	}
	if err := os.WriteFile(filepath.Join(path, "stale"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	path, err = w.Create(ctx, "issue-1")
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
	orphan, err := w.Create(ctx, "issue-1")
	if err != nil {
		t.Fatal(err)
	}
	live, err := w.Create(ctx, "pr-2")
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
	w, _ := setup(t)
	path, err := w.Create(context.Background(), "issue-1")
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
}

func TestCreateFastForwardsDefaultBranch(t *testing.T) {
	w, head := setup(t)
	run(t, w.Checkout, "git", "checkout", "-q", "--detach")
	if _, err := w.Create(context.Background(), "issue-1"); err != nil {
		t.Fatal(err)
	}
	if got := run(t, w.Checkout, "git", "rev-parse", "main"); got != head {
		t.Errorf("main = %s, want %s", got, head)
	}
}
