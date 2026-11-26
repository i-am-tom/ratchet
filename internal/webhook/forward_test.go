package webhook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestForwardRestartsUntilCancelled(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	stub := filepath.Join(dir, "gh")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\necho \"$@\" >> '"+out+"'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stderr bytes.Buffer
	done := make(chan struct{})
	go func() {
		forward(ctx, stub, "a/b", "http://127.0.0.1:1", "s3cret", time.Millisecond, &stderr)
		close(done)
	}()

	deadline := time.Now().Add(10 * time.Second)
	var lines []string
	for len(lines) < 2 {
		if time.Now().After(deadline) {
			t.Fatal("stub was not run twice")
		}
		time.Sleep(time.Millisecond)
		data, _ := os.ReadFile(out)
		lines = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	cancel()
	<-done

	want := "webhook forward --repo=a/b --events=" + events + " --url=http://127.0.0.1:1 --secret=s3cret"
	if lines[0] != want {
		t.Errorf("args = %q, want %q", lines[0], want)
	}
	if !strings.Contains(stderr.String(), "gh webhook forward") {
		t.Errorf("stderr = %q, want a gh webhook forward error", stderr.String())
	}
}
