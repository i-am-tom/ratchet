package decide

import (
	"path/filepath"
	"testing"
)

func TestIdleReasons(t *testing.T) {
	for _, c := range []struct {
		d    Decision
		want bool
	}{
		{skip("awaiting sign-off"), true},
		{skip("sub-issues awaiting sign-off"), true},
		{skip("sub-issues awaiting approval"), true},
		{skip("waiting on answer"), true},
		{skip("blocked by #N", 3), true},
		{skip("awaiting review"), true},
		{skip("sub-issues in review"), true},
		{skip("untrusted author"), true},
		{skip("has PR #N", 10), true},
		{skip("part of #N", 1), true},
		{skip("waiting for #N to merge", 2), true},
		{skip("worker failed"), true},
		{skip("base branch is red"), true},
		{skip("worker running"), false},
		{skip("waiting for a worker slot"), false},
		{skip("worker running on #N", 4, 10), false},
		{skip("stack worker running"), false},
		{skip("stack worker running on #N", 1), false},
		{skip("stack busy (#N)", 2), false},
		{skip("approved, worker running"), false},
		{skip("approved, stack worker running on #N", 1), false},
		{skip("approved, stack busy (#N)", 2), false},
		{skip("approved, waiting for CI"), false},
		{skip("approved, waiting for CI on the new base"), false},
		{skip("approved, waiting for mergeability"), false},
		{skip("waiting for #N to retarget", 2), false},
		{skip("something new"), false},
	} {
		if got := Idle(Snapshot{}, Running{}, []Decision{c.d}); got != c.want {
			t.Errorf("Idle(skip: %s) = %v, want %v", c.d.Reason, got, c.want)
		}
	}
}

func TestIdle(t *testing.T) {
	waiting := []Decision{skip("awaiting review"), skip("part of #N", 1)}
	for name, c := range map[string]struct {
		snap Snapshot
		r    Running
		ds   []Decision
		want bool
	}{
		"empty":           {want: true},
		"human skips":     {ds: waiting, want: true},
		"CI done":         {snap: Snapshot{PRs: []PR{{CI: "success"}, {CI: "failure"}}}, ds: waiting, want: true},
		"CI pending":      {snap: Snapshot{PRs: []PR{{CI: "success"}, {CI: "pending"}}}, ds: waiting},
		"issue worker":    {r: Running{Issues: []int{1}}, ds: waiting},
		"PR worker":       {r: Running{PRs: []int{1}}, ds: waiting},
		"stack worker":    {r: Running{Stacks: []int{1}}, ds: waiting},
		"action":          {ds: append(waiting, Decision{Action: "merge"})},
		"busy skip":       {ds: append(waiting, skip("stack busy (#4)"))},
		"unclassified":    {ds: append(waiting, skip("no rule"))},
		"spawn is action": {ds: []Decision{{Action: "spawn issue worker"}}},
	} {
		if got := Idle(c.snap, c.r, c.ds); got != c.want {
			t.Errorf("%s: Idle = %v, want %v", name, got, c.want)
		}
	}
}

func TestEveryGoldenSkipIsClassified(t *testing.T) {
	snaps, err := filepath.Glob("testdata/*/snapshot.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, snap := range snaps {
		c := load(t, filepath.Dir(snap))
		for _, d := range Decide(c.Snapshot, c.Running) {
			if _, ok := reasons[d.Reason]; d.Action == Skip && !ok {
				t.Errorf("%s: %q is not classified in reasons", snap, d.Reason)
			}
		}
	}
}
