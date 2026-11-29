package decide

import (
	"path/filepath"
	"testing"
)

func TestIdleReasons(t *testing.T) {
	for detail, want := range map[string]bool{
		"awaiting sign-off":                        true,
		"sub-issues awaiting sign-off":             true,
		"sub-issues awaiting approval":             true,
		"waiting on answer":                        true,
		"blocked by #3":                            true,
		"awaiting review":                          true,
		"sub-issues in review":                     true,
		"untrusted author":                         true,
		"has PR #10":                               true,
		"part of #1":                               true,
		"waiting for #2 to merge":                  true,
		"worker failed":                            true,
		"base branch is red":                       true,
		"worker running":                           false,
		"waiting for a worker slot":                false,
		"worker running on #4, #10":                false,
		"stack worker running":                     false,
		"stack worker running on #1":               false,
		"stack busy (#2)":                          false,
		"approved, worker running":                 false,
		"approved, stack worker running on #1":     false,
		"approved, stack busy (#2)":                false,
		"approved, waiting for CI":                 false,
		"approved, waiting for CI on the new base": false,
		"approved, waiting for mergeability":       false,
		"waiting for #2 to retarget":               false,
		"something new":                            false,
	} {
		if got := Idle(Snapshot{}, Running{}, []Decision{skip(detail)}); got != want {
			t.Errorf("Idle(skip: %s) = %v, want %v", detail, got, want)
		}
	}
}

func TestIdle(t *testing.T) {
	waiting := []Decision{skip("awaiting review"), skip("part of #1")}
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
			if _, ok := reasons[reason(d)]; d.Action == "skip" && !ok {
				t.Errorf("%s: %q is not classified in reasons", snap, d.Detail)
			}
		}
	}
}
