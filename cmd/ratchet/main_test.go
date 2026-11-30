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
	"strings"
	"testing"
	"time"
)

func TestPositionalArg(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"run"}, "", &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.HasPrefix(stderr.String(), "usage: ratchet") {
		t.Errorf("stderr = %q, want usage", stderr.String())
	}
}

const spawnable = `{"number":1,"author":{"login":"owner"},"title":"Do it","body":"Do it","labels":{"nodes":[{"name":"ready"}]},"comments":{"nodes":[]},"subIssues":{"nodes":[]},"closedByPullRequestsReferences":{"nodes":[]},"blockedBy":{"nodes":[]}}`

func fakeGitHub(t *testing.T, issues string) string {
	return gatedGitHub(t, issues, nil)
}

func gatedGitHub(t *testing.T, issues string, gate func()) string {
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
		if gate != nil && strings.Contains(body.Query, "issues(states: OPEN") {
			gate()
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
	t.Setenv("RATCHET_WEBHOOK_SECRET", "hook")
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
	if err := os.WriteFile(path, []byte("repo: acme/widgets\ntrusted: [owner]\ncheckout: "+dir+"\nlisten: 127.0.0.1:0\nworker:\n  command: "+command+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

const readCheck = `[sh, -c, "cat >/dev/null; cat check"]`

func TestBanner(t *testing.T) {
	if b := banner(); !strings.HasPrefix(b, "ratchet ") || b == "ratchet " {
		t.Errorf("banner = %q, want ratchet plus a version", b)
	}
}

func TestMissingConfig(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"--config", filepath.Join(t.TempDir(), "missing.yaml")}
	if code := run(context.Background(), args, "", &stdout, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
}

func TestRunUntilIdleExits(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"--config", writeConfig(t, readCheck), "--until-idle"}
	if code := run(context.Background(), args, fakeGitHub(t, ""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
}

func TestRunStopsForwarderBeforeExit(t *testing.T) {
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	marker := filepath.Join(dir, "cleaned")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo t0k3n; exit 0; fi\n" +
		"trap 'echo done > '" + marker + "'; exit 0' INT\n" +
		"echo ok > '" + ready + "'\n" +
		"while true; do sleep 1; done\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	path := writeConfig(t, readCheck)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("forward: true\nforward_user: hubuser\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	api := gatedGitHub(t, "", func() {
		deadline := time.Now().Add(10 * time.Second)
		for {
			if _, err := os.Stat(ready); err == nil || time.Now().After(deadline) {
				return
			}
			time.Sleep(time.Millisecond)
		}
	})

	var stdout, stderr bytes.Buffer
	args := []string{"--config", path, "--until-idle"}
	if code := run(context.Background(), args, api, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("forwarder was not interrupted before run returned; stderr = %s", stderr.String())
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
	args := []string{"--config", writeConfig(t, command)}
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
	var stdout, stderr bytes.Buffer
	args := []string{"--config", writeConfig(t, "[false]")}
	if code := run(context.Background(), args, fakeGitHub(t, ""), &stdout, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "could not read a file in its worktree") {
		t.Errorf("stderr = %s", stderr.String())
	}
}

func TestMissingSecret(t *testing.T) {
	var stdout, stderr bytes.Buffer
	path := writeConfig(t, readCheck)
	t.Setenv("RATCHET_WEBHOOK_SECRET", "")
	if code := run(context.Background(), []string{"--config", path}, "", &stdout, &stderr); code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "RATCHET_WEBHOOK_SECRET") {
		t.Errorf("stderr = %q, want one naming RATCHET_WEBHOOK_SECRET", stderr.String())
	}
}
