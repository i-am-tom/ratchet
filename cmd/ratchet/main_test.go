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

const spawnable = `{"number":1,"author":{"login":"owner"},"body":"Do it","comments":{"nodes":[]},"subIssues":{"nodes":[]},"closedByPullRequestsReferences":{"nodes":[]},"blockedBy":{"nodes":[]}}`

func fakeGitHub(t *testing.T, issues string) string {
	responses := map[string]string{
		"viewer":                      `{"data":{"viewer":{"login":"intern-beef"}}}`,
		"issues(states: OPEN":         `{"data":{"repository":{"issues":{"pageInfo":{"hasNextPage":false},"nodes":[` + issues + `]}}}}`,
		"pullRequests(states: OPEN":   `{"data":{"repository":{"pullRequests":{"pageInfo":{"hasNextPage":false},"nodes":[]}}}}`,
		"pullRequests(states: MERGED": `{"data":{"repository":{"pullRequests":{"nodes":[]}}}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

func writeConfig(t *testing.T) string {
	t.Setenv("GITHUB_TOKEN", "secret")
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	path := filepath.Join(dir, "ratchet.yaml")
	if err := os.WriteFile(path, []byte("repo: acme/widgets\nowner: owner\ncheckout: "+dir+"\nworker:\n  command: [false]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestOnceDryRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	args := []string{"once", "--config", writeConfig(t), "--dry-run"}
	if code := run(context.Background(), args, fakeGitHub(t, spawnable), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
	if !regexp.MustCompile(`issue +#1 +- +spawn issue worker +-\n`).MatchString(stdout.String()) {
		t.Errorf("stdout:\n%s", stdout.String())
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
	args := []string{"run", "--config", writeConfig(t), "--until-idle"}
	if code := run(context.Background(), args, fakeGitHub(t, ""), &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr = %s", code, stderr.String())
	}
}
