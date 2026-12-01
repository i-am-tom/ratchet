package worker

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

type Worktrees struct {
	Checkout string
	Branch   string
	Token    string
}

func (w Worktrees) dir() string {
	return filepath.Join(w.Checkout, ".ratchet", "worktrees")
}

type Spec struct {
	Branch string
	Head   string
	Base   string
	Stack  []string
	Detach string
}

func (w Worktrees) Create(ctx context.Context, key string, spec Spec) (string, []string, error) {
	if err := w.Remove(ctx, key); err != nil {
		return "", nil, err
	}
	if err := w.exclude(ctx); err != nil {
		return "", nil, err
	}
	refs := []string{w.Branch}
	if spec.Head != "" {
		refs = append(refs, spec.Head, spec.Base)
	}
	refs = append(refs, spec.Stack...)
	if spec.Detach != "" {
		refs = append(refs, spec.Detach)
	}
	if err := git(ctx, w.Checkout, append([]string{"fetch", "origin"}, refs...)...); err != nil {
		return "", nil, err
	}
	path := filepath.Join(w.dir(), key)
	switch {
	case spec.Branch != "":
		if git(ctx, w.Checkout, "fetch", "origin", spec.Branch) == nil {
			if err := git(ctx, w.Checkout, "worktree", "add", "-B", spec.Branch, path, "origin/"+spec.Branch); err != nil {
				return "", nil, err
			}
			if err := git(ctx, path, "-c", "user.name=ratchet", "-c", "user.email=ratchet@localhost", "rebase", "origin/"+w.Branch); err != nil {
				return conflicted(ctx, path, err)
			}
			return path, nil, nil
		}
		if err := git(ctx, w.Checkout, "worktree", "add", "-B", spec.Branch, path, "origin/"+w.Branch); err != nil {
			return "", nil, err
		}
	case spec.Head != "" && len(spec.Stack) > 0:
		if err := w.clone(ctx, path); err != nil {
			return "", nil, err
		}
		if err := git(ctx, path, "checkout", "-B", spec.Head, "origin/"+spec.Head); err != nil {
			return "", nil, err
		}
		for _, b := range spec.Stack {
			if b != spec.Head {
				if err := git(ctx, path, "branch", "-f", b, "origin/"+b); err != nil {
					return "", nil, err
				}
			}
		}
		if err := w.gh(ctx, path, append([]string{"stack", "init", "--adopt"}, spec.Stack...)...); err != nil {
			return "", nil, err
		}
		if err := git(ctx, path, "checkout", spec.Head); err != nil {
			return "", nil, err
		}
		if err := w.gh(ctx, path, "stack", "rebase"); err != nil {
			return conflicted(ctx, path, err)
		}
		return path, nil, nil
	case spec.Head != "":
		if err := git(ctx, w.Checkout, "worktree", "add", "-B", spec.Head, path, "origin/"+spec.Head); err != nil {
			return "", nil, err
		}
		if err := git(ctx, path, "-c", "user.name=ratchet", "-c", "user.email=ratchet@localhost", "rebase", "origin/"+spec.Base); err != nil {
			return conflicted(ctx, path, err)
		}
	case spec.Detach != "":
		if err := git(ctx, w.Checkout, "worktree", "add", "--detach", path, "origin/"+spec.Detach); err != nil {
			return "", nil, err
		}
	default:
		if err := w.clone(ctx, path); err != nil {
			return "", nil, err
		}
	}
	return path, nil, nil
}

func (w Worktrees) clone(ctx context.Context, path string) error {
	src, err := filepath.Abs(w.Checkout)
	if err != nil {
		return err
	}
	urls, err := gitLines(ctx, w.Checkout, "remote", "get-url", "origin")
	if err != nil || len(urls) == 0 {
		return fmt.Errorf("remote get-url origin: %w", err)
	}
	if err := git(ctx, w.Checkout, "clone", "--quiet", "--no-checkout", src, path); err != nil {
		return err
	}
	if err := git(ctx, path, "remote", "set-url", "origin", urls[0]); err != nil {
		return err
	}
	if err := git(ctx, path, "fetch", "--quiet", src, "+refs/remotes/origin/*:refs/remotes/origin/*"); err != nil {
		return err
	}
	if err := git(ctx, path, "checkout", "--detach", "origin/"+w.Branch); err != nil {
		return err
	}
	if err := git(ctx, path, "fetch", "--quiet", src, "+refs/heads/*:refs/heads/*"); err != nil {
		return err
	}
	if err := git(ctx, path, "branch", "-f", w.Branch, "origin/"+w.Branch); err != nil {
		return err
	}
	info := filepath.Join(path, ".git", "info")
	if err := os.MkdirAll(info, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(info, "exclude"), []byte(".ratchet/\n"), 0o644)
}

func (w Worktrees) Remove(ctx context.Context, key string) error {
	path := filepath.Join(w.dir(), key)
	if err := git(ctx, w.Checkout, "worktree", "remove", "--force", path); err != nil {
		if err := os.RemoveAll(path); err != nil {
			return err
		}
	}
	return git(ctx, w.Checkout, "worktree", "prune")
}

func (w Worktrees) GC(ctx context.Context, running []string) error {
	entries, err := os.ReadDir(w.dir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !slices.Contains(running, e.Name()) {
			errs = append(errs, w.Remove(ctx, e.Name()))
		}
	}
	errs = append(errs, git(ctx, w.Checkout, "worktree", "prune"))
	return errors.Join(errs...)
}

func (w Worktrees) exclude(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "git", "rev-parse", "--git-common-dir")
	cmd.Dir = w.Checkout
	out, err := cmd.Output()
	if err != nil {
		return fmt.Errorf("git rev-parse --git-common-dir: %w", err)
	}
	dir := strings.TrimSpace(string(out))
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(w.Checkout, dir)
	}
	path := filepath.Join(dir, "info", "exclude")
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if slices.Contains(strings.Split(string(data), "\n"), ".ratchet/") {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, ".ratchet/\n"...), 0o644)
}

func conflicted(ctx context.Context, path string, err error) (string, []string, error) {
	conflicts, cerr := gitLines(ctx, path, "diff", "--name-only", "--diff-filter=U")
	if cerr != nil || len(conflicts) == 0 {
		return "", nil, errors.Join(err, cerr)
	}
	return path, conflicts, nil
}

func (w Worktrees) gh(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "gh", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GH_TOKEN="+w.Token)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("gh %v: %w: %s", args, err, out)
	}
	return nil
}

func git(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %v: %w: %s", args, err, out)
	}
	return nil
}

func gitLines(ctx context.Context, dir string, args ...string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %v: %w", args, err)
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}
