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

func TestForwardRestartsUntilCancelled(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "ambient")
	t.Setenv("GH_TOKEN", "ambient")
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo \"auth $@\" >> '" + out + "'; echo t0k3n; exit 0; fi\n" +
		"echo \"$@ GH_TOKEN=$GH_TOKEN GITHUB_TOKEN=${GITHUB_TOKEN-unset}\" >> '" + out + "'\n" +
		"exit 1\n"
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stderr bytes.Buffer
	done := make(chan struct{})
	go func() {
		forward(ctx, stub, "a/b", "hubuser", "http://127.0.0.1:1", "s3cret", time.Millisecond, &stderr)
		close(done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	var lines []string
	for len(lines) < 4 {
		if time.Now().After(deadline) {
			t.Fatal("stub was not run twice")
		}
		time.Sleep(time.Millisecond)
		data, _ := os.ReadFile(out)
		lines = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	cancel()
	<-done

	if want := "auth auth token --user hubuser"; lines[0] != want {
		t.Errorf("args = %q, want %q", lines[0], want)
	}
	want := "webhook forward --repo=a/b --events=" + events + " --url=http://127.0.0.1:1 --secret=s3cret GH_TOKEN=t0k3n GITHUB_TOKEN=unset"
	if lines[1] != want {
		t.Errorf("args = %q, want %q", lines[1], want)
	}
	if !strings.Contains(stderr.String(), "gh webhook forward") {
		t.Errorf("stderr = %q, want a gh webhook forward error", stderr.String())
	}
}

func TestRunKillsProcessGroupOnCancel(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "pid")
	stub := filepath.Join(dir, "gh")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = auth ]; then echo t0k3n; exit 0; fi\n" +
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
