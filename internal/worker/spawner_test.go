package worker

import (
	"bytes"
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

func prompt(_ context.Context, d decide.Decision) (string, error) {
	return "work on " + d.String(), nil
}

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
	s := New(w, []string{"sh", "-c", "cat; echo; git rev-parse HEAD; pwd; echo $GH_TOKEN; exit 1"}, "tok", 2, prompt)
	s.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	d := decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker", State: "comment 1"}
	if err := s.Spawn(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Issues: []int{7}}) {
		t.Errorf("running = %+v", got)
	}
	wait(t, s)
	log := filepath.Join(w.Checkout, ".ratchet", "logs", "issue-7-20260102T030405Z.log")
	failed := decide.Failed{Kind: "issue", Number: 7, State: "comment 1", Status: "exit status 1", Log: log}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Failed: []decide.Failed{failed}}) {
		t.Errorf("running after exit = %+v", got)
	}
	s.Reported("issue", 7, 99)
	failed.Report = 99
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Failed: []decide.Failed{failed}}) {
		t.Errorf("running after report = %+v", got)
	}
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 5 || lines[0] != "work on issue #7: spawn issue worker" || lines[1] != head || filepath.Base(lines[2]) != "issue-7" || lines[3] != "tok" || lines[4] != "ratchet: exit status 1" {
		t.Fatalf("log:\n%s", out)
	}
	if exists(lines[2]) {
		t.Error("worktree not removed after exit")
	}
}

func TestSpawnCapsParallelism(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, "", 2, prompt)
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
	for r := s.Running(); len(r.Issues)+len(r.Stacks) > 0; r = s.Running() {
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", r)
		}
		wait(t, s)
	}
}

func TestSpawnDiscussionWorkerKeyedByIssue(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, "", 2, Prompt("o/r", fixture{}))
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
	if got := s.Running().Failed; len(got) != 1 {
		t.Fatalf("failed = %+v, want one", got)
	}
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Issues: []int{9}}) {
		t.Errorf("running after respawn = %+v", got)
	}
	wait(t, s)
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		command []string
		ok      bool
	}{
		{[]string{"sh", "-c", "cat >/dev/null; cat check"}, true},
		{[]string{"sh", "-c", "echo permission denied"}, false},
		{[]string{"false"}, false},
	} {
		w, _ := setup(t)
		err := New(w, tc.command, "", 1, prompt).Check(context.Background())
		if (err == nil) != tc.ok {
			t.Errorf("%q: err = %v", tc.command, err)
		}
		if exists(filepath.Join(w.dir(), "check")) {
			t.Errorf("%q: check worktree not removed", tc.command)
		}
		if exists(filepath.Join(w.Checkout, ".ratchet", "logs")) {
			t.Errorf("%q: check left a log", tc.command)
		}
	}
}

func TestSpawnKeepsEveryRunsLog(t *testing.T) {
	w, _ := setup(t)
	s := New(w, []string{"sh", "-c", `cat; exit "$(ls "$0" | wc -l)"`, filepath.Join(w.Checkout, ".ratchet", "logs")}, "", 2, prompt)
	var stderr bytes.Buffer
	s.Stderr = &stderr
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return now }
	d := decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}
	for range 2 {
		if err := s.Spawn(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		wait(t, s)
		now = now.Add(time.Minute)
	}
	logs := filepath.Join(w.Checkout, ".ratchet", "logs")
	first, second := filepath.Join(logs, "issue-7-20260102T030405Z.log"), filepath.Join(logs, "issue-7-20260102T030505Z.log")
	for _, p := range []string{first, second} {
		if out, err := os.ReadFile(p); err != nil || !strings.HasPrefix(string(out), "work on issue #7") {
			t.Errorf("%s: %q, %v", p, out, err)
		}
	}
	want := "ratchet: issue-7 exit status 1, log: " + first + "\nratchet: issue-7 exit status 2, log: " + second + "\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

func TestSpawnDeletesLogOfSuccessfulRun(t *testing.T) {
	w, _ := setup(t)
	s := New(w, []string{"sh", "-c", "cat"}, "", 2, prompt)
	var stderr bytes.Buffer
	s.Stderr = &stderr
	s.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if p := filepath.Join(w.Checkout, ".ratchet", "logs", "issue-7-20260102T030405Z.log"); exists(p) {
		t.Errorf("log of successful run kept: %s", p)
	}
	if want := "ratchet: issue-7 exit status 0\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}
