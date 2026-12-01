package webhook

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestErrorLine(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"one\ntwo\n", "two"},
		{"Error: boom\nUsage:\n  -U, --url string  Address\n", "boom"},
		{"noise\nError: first\nError: second\ntrailing usage\n", "second"},
	} {
		if got := errorLine(tc.in); got != tc.want {
			t.Errorf("errorLine(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRunFailsWithLastStderrLine(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ambient")
	t.Setenv("GH_TOKEN", "ambient")
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo \"auth $@\" >> '" + out + "'; echo t0k3n; exit 0; fi\n" +
		"echo \"$@ GH_TOKEN=$GH_TOKEN GITHUB_TOKEN=${GITHUB_TOKEN-unset}\" >> '" + out + "'\n" +
		"echo 'extension noise' >&2\n" +
		"echo 'error connecting to forwarder' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	err := run(context.Background(), stub, "a/b", "hubuser", "http://127.0.0.1:1", "s3cret", &stderr)
	if err == nil || err.Error() != "error connecting to forwarder" {
		t.Errorf("err = %v, want the last stderr line", err)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q, want gh's noise buffered, not streamed", stderr.String())
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("stub calls = %q, want 2 (no restart)", lines)
	}
	if want := "auth auth token --user hubuser"; lines[0] != want {
		t.Errorf("args = %q, want %q", lines[0], want)
	}
	want := "webhook forward --repo=a/b --events=" + events + " --url=http://127.0.0.1:1 --secret=s3cret GH_TOKEN=t0k3n GITHUB_TOKEN=unset"
	if lines[1] != want {
		t.Errorf("args = %q, want %q", lines[1], want)
	}
}

func TestRunKillsProcessGroupOnCancel(t *testing.T) {
	old := killDelay
	killDelay = 50 * time.Millisecond
	t.Cleanup(func() { killDelay = old })

	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo t0k3n; exit 0; fi\n" +
		"trap '' INT\n" +
		"sleep 60 &\n" +
		"echo $! > '" + pidFile + "'\n" +
		"wait\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		run(ctx, stub, "a/b", "hubuser", "http://127.0.0.1:1", "s3cret", io.Discard)
		close(done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	var pid int
	for pid == 0 {
		if time.Now().After(deadline) {
			t.Fatal("stub never spawned its child")
		}
		time.Sleep(time.Millisecond)
		if data, err := os.ReadFile(pidFile); err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	cancel()
	<-done

	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("child %d survived cancellation", pid)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRunInterruptsBeforeKillOnCancel(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "cleaned")
	ready := filepath.Join(dir, "ready")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo t0k3n; exit 0; fi\n" +
		"trap 'echo done > '" + marker + "'; exit 0' INT\n" +
		"echo ok > '" + ready + "'\n" +
		"while true; do sleep 1; done\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		run(ctx, stub, "a/b", "hubuser", "http://127.0.0.1:1", "s3cret", io.Discard)
		close(done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stub never started")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done

	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stub was killed before its INT trap could clean up")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRunDeletesLeftoverHook(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo t0k3n; exit 0; fi\n" +
		"if [ \"$1\" = api ]; then\n" +
		"  echo \"$@ GH_TOKEN=$GH_TOKEN\" >> '" + out + "'\n" +
		"  case \"$*\" in *--jq*) echo 123; echo 456;; esac\n" +
		"  exit 0\n" +
		"fi\n" +
		"echo 'Error: error creating webhook: HTTP 422: Validation Failed' >&2\n" +
		"echo 'Hook already exists on this repository' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	err := run(context.Background(), stub, "a/b", "hubuser", "http://127.0.0.1:1", "s3cret", &stderr)
	if err == nil {
		t.Fatal("run succeeded, want an error")
	}
	if want := "error creating webhook: HTTP 422: Validation Failed"; err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}

	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("api was never called: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 3 {
		t.Fatalf("api calls = %q, want 3", lines)
	}
	if want := `api repos/a/b/hooks --jq .[] | select(.name == "cli") | .id GH_TOKEN=t0k3n`; lines[0] != want {
		t.Errorf("args = %q, want %q", lines[0], want)
	}
	for i, id := range []string{"123", "456"} {
		if want := "api --method=DELETE repos/a/b/hooks/" + id + " GH_TOKEN=t0k3n"; lines[i+1] != want {
			t.Errorf("args = %q, want %q", lines[i+1], want)
		}
	}
	if strings.Contains(stderr.String(), "Hook already exists") {
		t.Errorf("stderr = %q, want gh's noise buffered, not streamed", stderr.String())
	}
}
