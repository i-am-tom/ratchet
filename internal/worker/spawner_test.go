package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/loop"
)

var _ loop.Spawner = (*Spawner)(nil)

func prompt(d decide.Decision) (string, error) { return "work on " + d.String(), nil }

func wait(t *testing.T, s *Spawner) {
	t.Helper()
	select {
	case <-s.Exited:
	case <-time.After(10 * time.Second):
		t.Fatal("no exit signal")
	}
}

func TestSpawnRunsCommandInWorktree(t *testing.T) {
	w, head := setup(t)
	s := New(w, []string{"sh", "-c", "cat; echo; git rev-parse HEAD; pwd"}, 2, prompt)
	d := decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}
	if err := s.Spawn(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Issues: []int{7}}) {
		t.Errorf("running = %+v", got)
	}
	wait(t, s)
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{}) {
		t.Errorf("running after exit = %+v", got)
	}
	out, err := os.ReadFile(filepath.Join(w.Checkout, ".ratchet", "logs", "issue-7.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 3 || lines[0] != "work on issue #7: spawn issue worker" || lines[1] != head || filepath.Base(lines[2]) != "issue-7" {
		t.Fatalf("log:\n%s", out)
	}
	if exists(lines[2]) {
		t.Error("worktree not removed after exit")
	}
}

func TestSpawnCapsParallelism(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, 2, prompt)
	ctx := context.Background()
	for _, d := range []decide.Decision{
		{Number: 1, Action: "spawn issue worker"},
		{Number: 2, Action: "spawn stack worker"},
	} {
		if err := s.Spawn(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Spawn(ctx, decide.Decision{Number: 3, Action: "spawn PR worker"}); !errors.Is(err, ErrFull) {
		t.Errorf("third spawn: %v, want ErrFull", err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Issues: []int{1}, Stacks: []int{2}}) {
		t.Errorf("running = %+v", got)
	}
	if err := s.GC(ctx); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"issue-1", "stack-2"} {
		if !exists(filepath.Join(w.dir(), k)) {
			t.Errorf("GC removed running worktree %s", k)
		}
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !reflect.DeepEqual(s.Running(), decide.Running{}) {
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", s.Running())
		}
		wait(t, s)
	}
}

func TestSpawnDiscussionWorkerKeyedByIssue(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, 2, Prompt("o/r"))
	ctx := context.Background()
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn discussion worker"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Issues: []int{9}}) {
		t.Errorf("running = %+v", got)
	}
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn issue worker"}); err == nil {
		t.Error("issue worker spawned while discussion worker running")
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
}
