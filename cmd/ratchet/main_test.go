package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestNoSubcommand(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), nil, "", &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.HasPrefix(stderr.String(), "usage: ratchet") {
		t.Errorf("stderr = %q, want usage", stderr.String())
	}
}

const spawnable = `{"number":1,"author":{"login":"owner"},"title":"Do it","body":"Do it","labels":{"nodes":[{"name":"ready"}]},"comments":{"nodes":[]},"subIssues":{"nodes":[]},"closedByPullRequestsReferences":{"nodes":[]},"blockedBy":{"nodes":[]}}`

func fakeGitHub(t *testing.T, issues string) string {
	responses := map[string]string{
		"viewer":                      `{"data":{"viewer":{"login":"intern-beef"}}}`,
		"issue(number:":               `{"data":{"repository":{"issue":{"number":1,"title":"Do it","author":{"login":"owner"},"body":"Do it","comments":{"nodes":[]},"subIssues":{"nodes":[]}}}}}`,
		"issues(states: OPEN":         `{"data":{"repository":{"issues":{"pageInfo":{"hasNextPage":false},"nodes":[` + issues + `]}}}}`,
		"pullRequests(states: OPEN":   `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":[]}}}}`,
		"pullRequests(states: MERGED": `{"data":{"repository":{"pullRequests":{"nodes":[]}}}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/comments") {
			w.Write([]byte(`{"id":1}`))
			return
		}
		var body struct{ Query string }
		json.NewDecoder(r.Body).Decode(&body)
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" || strings.HasPrefix(body.Query, "mutation") {
			t.Errorf("write: %s %s %s", r.Method, r.URL.Path, body.Query)
			http.Error(w, "write", http.StatusForbidden)
			return
		}
		for k, v := range responses {
			if strings.Contains(body.Query, k) {
				w.Write([]byte(v))
				return
			}
		}
		t.Errorf("unexpected query: %s", body.Query)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/graphql"
}

func writeConfig(t *testing.T, command string) string {
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("RATCHET_WEBHOOK_SECRET", "")
	root := t.TempDir()
	origin, dir := filepath.Join(root, "origin.git"), filepath.Join(root, "checkout")
	for _, args := range [][]string{
		{"git", "init", "-q", "--bare", "-b", "main", origin},
		{"git", "clone", "-q", origin, dir},
		{"git", "-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "one"},
		{"git", "-C", dir, "push", "-q", "origin", "HEAD:main"},
	} {
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
	}
	path := filepath.Join(dir, "ratchet.yaml")
	if err := os.WriteFile(path, []byte("repo: acme/widgets\ntrusted: [owner]\ncheckout: "+dir+"\nworker:\n  command: "+command+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const readCheck = `[sh, -c, "cat >/dev/null; cat check"]`

func TestOnceDryRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"once", "--config", writeConfig(t, "[false]"), "--dry-run"}
	if code := run(context.Background(), args, fakeGitHub(t, spawnable), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !regexp.MustCompile(`issue +#1 +Do it +- +spawn issue worker +-\n`).MatchString(stdout.String()) {
		t.Errorf("stdout:\n%s", stdout.String())
	}
	if !strings.HasPrefix(stdout.String(), "ratchet ") {
		t.Errorf("stdout = %q, want version banner first", stdout.String())
	}
}

func TestBanner(t *testing.T) {
	if b := banner(); !strings.HasPrefix(b, "ratchet ") || b == "ratchet " {
		t.Errorf("banner = %q, want ratchet plus a version", b)
	}
}

func TestOnceMissingConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"once", "--config", filepath.Join(t.TempDir(), "missing.yaml")}
	if code := run(context.Background(), args, "", &stdout, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}

func TestRunUntilIdleExits(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"run", "--config", writeConfig(t, readCheck), "--until-idle"}
	if code := run(context.Background(), args, fakeGitHub(t, ""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
}

func TestRunDrainsWorkers(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	command := `[sh, -c, "cat >/dev/null; cat check 2>/dev/null && exit 0; touch ` + started + `; sleep 0.2"]`
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for range 1000 {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	var stdout, stderr bytes.Buffer
	args := []string{"run", "--config", writeConfig(t, command)}
	if code := run(ctx, args, fakeGitHub(t, spawnable), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "waiting for running workers") {
		t.Errorf("stderr = %q, want drain notice", stderr.String())
	}
	if !strings.Contains(stderr.String(), "issue-1 exit status 0") {
		t.Errorf("stderr = %q, want drained worker exit", stderr.String())
	}
}

func TestStartupCheckFails(t *testing.T) {
	for _, cmd := range []string{"once", "run"} {
		var stdout, stderr bytes.Buffer
		args := []string{cmd, "--config", writeConfig(t, "[false]")}
		if code := run(context.Background(), args, fakeGitHub(t, ""), &stdout, &stderr); code != 1 {
			t.Errorf("%s: exit code = %d, want 1", cmd, code)
		}
		if !strings.Contains(stderr.String(), "could not read a file in its worktree") {
			t.Errorf("%s: stderr = %s", cmd, stderr.String())
		}
	}
}
