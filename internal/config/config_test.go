package config

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	t.Setenv("HOME", "/home/test")
	t.Setenv("RATCHET_GITHUB_TOKEN", "secret")
	t.Setenv("RATCHET_EMPTY_TOKEN", "")

	defaultBackoff := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, time.Hour}
	cases := map[string]struct {
		want *Config
		err  string
	}{
		"full.yaml": {want: &Config{
			Repo:     "i-am-tom/ratchet",
			Owner:    "i-am-tom",
			Trusted:  []string{"i-am-tom"},
			TokenEnv: "RATCHET_GITHUB_TOKEN",
			Token:    "secret",
			Checkout: "/home/test/src/ratchet",
			Worker:   Worker{Command: []string{"claude", "-p"}, MaxParallel: 4},
			Backoff:  defaultBackoff,
		}},
		"defaults.yaml": {want: &Config{
			Repo:     "a/b",
			Owner:    "alice",
			Trusted:  []string{"bob", "alice"},
			TokenEnv: "RATCHET_GITHUB_TOKEN",
			Token:    "secret",
			Checkout: "/srv/b",
			Worker:   Worker{Command: []string{"claude"}, MaxParallel: 4},
			Backoff:  defaultBackoff,
		}},
		"custom_backoff.yaml": {want: &Config{
			Repo:     "a/b",
			TokenEnv: "RATCHET_GITHUB_TOKEN",
			Token:    "secret",
			Worker:   Worker{Command: []string{"claude"}, MaxParallel: 2},
			Backoff:  []time.Duration{30 * time.Second, 2 * time.Minute},
		}},
		"missing_repo.yaml":  {err: "repo: missing"},
		"bad_repo.yaml":      {err: `repo: "ratchet" is not owner/name`},
		"unset_token.yaml":   {err: `token_env: environment variable "RATCHET_UNSET_TOKEN" is unset or empty`},
		"empty_token.yaml":   {err: `token_env: environment variable "RATCHET_EMPTY_TOKEN" is unset or empty`},
		"empty_command.yaml": {err: "worker.command: empty"},
		"bad_duration.yaml":  {err: "backoff[1]:"},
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
