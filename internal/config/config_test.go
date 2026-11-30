package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/i-am-tom/ratchet/internal/decide"
)

func TestLoad(t *testing.T) {
	t.Setenv("HOME", "/home/test")
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("RATCHET_WEBHOOK_SECRET", "hook")
	if err := os.Chmod("testdata/scripts/pr-body", 0o755); err != nil {
		t.Fatal(err)
	}

	cases := map[string]struct {
		want *Config
		err  string
	}{
		"full.yaml": {want: &Config{
			Repo:          "i-am-tom/ratchet",
			Trusted:       []string{"i-am-tom"},
			Token:         "secret",
			Checkout:      "/home/test/src/ratchet",
			Worker:        Worker{Command: []string{"claude", "-p"}, MaxParallel: 4},
			Listen:        "127.0.0.1:9000",
			Forward:       true,
			ForwardUser:   "i-am-tom",
			WebhookSecret: "hook",
			PRBody:        "testdata/scripts/pr-body",
		}},
		"defaults.yaml": {want: &Config{
			Repo:          "a/b",
			Trusted:       []string{"bob", "alice"},
			Token:         "secret",
			Checkout:      "/srv/b",
			Worker:        Worker{Command: []string{"claude"}, MaxParallel: 4},
			Listen:        ":8080",
			WebhookSecret: "hook",
		}},
		"max_parallel.yaml": {want: &Config{
			Repo:          "a/b",
			Token:         "secret",
			Worker:        Worker{Command: []string{"claude"}, MaxParallel: 2},
			Listen:        ":8080",
			WebhookSecret: "hook",
		}},
		"tasks.yaml": {want: &Config{
			Repo:          "a/b",
			Token:         "secret",
			Worker:        Worker{Command: []string{"claude"}, MaxParallel: 4},
			Listen:        ":8080",
			WebhookSecret: "hook",
			Tasks: []decide.Task{
				{Title: "Audit the docs", Body: "Check the documentation for drift.", Every: "month"},
				{Title: "Hunt a bug", Every: "day"},
			},
		}},
		"bad_task.yaml":             {err: `tasks/fortnight.yaml: every must be day, week or month, not "fortnight"`},
		"bad_pr_body.yaml":          {err: "pr_body: stat testdata/scripts/missing"},
		"unexec_pr_body.yaml":       {err: "pr_body: testdata/scripts/unexec is not an executable file"},
		"missing_forward_user.yaml": {err: "forward: forward_user missing"},
		"missing_repo.yaml":         {err: "repo: missing"},
		"bad_repo.yaml":             {err: `repo: "ratchet" is not owner/name`},
		"empty_command.yaml":        {err: "worker.command: empty"},
	}

	paths, err := filepath.Glob("testdata/*.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != len(cases) {
		t.Fatalf("got %d testdata files, want %d", len(paths), len(cases))
	}
	for _, path := range paths {
		name := filepath.Base(path)
		t.Run(name, func(t *testing.T) {
			tc, ok := cases[name]
			if !ok {
				t.Fatalf("no expectation for %s", name)
			}
			got, err := Load(path)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("got error %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLoadForwardSecret(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("RATCHET_WEBHOOK_SECRET", "")
	_, err := Load("testdata/full.yaml")
	if err == nil || !strings.Contains(err.Error(), "RATCHET_WEBHOOK_SECRET") {
		t.Fatalf("got error %v, want one naming RATCHET_WEBHOOK_SECRET", err)
	}
}

func TestLoadToken(t *testing.T) {
	for name, set := range map[string]bool{"unset": false, "empty": true} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", "")
			if !set {
				os.Unsetenv("GITHUB_TOKEN")
			}
			_, err := Load("testdata/full.yaml")
			if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
				t.Fatalf("got error %v, want one naming GITHUB_TOKEN", err)
			}
		})
	}
}
