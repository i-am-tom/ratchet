package decide

import (
	"reflect"
	"testing"
	"time"
)

func TestStamp(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC) // a Sunday, ISO week 48
	for every, want := range map[string]string{
		"day":   "Audit the docs (2026-11-29)",
		"week":  "Audit the docs (2026-W48)",
		"month": "Audit the docs (2026-11)",
	} {
		if got := (Task{Title: "Audit the docs", Every: every}).Stamp(now); got != want {
			t.Errorf("%s: got %q, want %q", every, got, want)
		}
	}
}

func TestTasksOpenOncePerPeriod(t *testing.T) {
	s := Snapshot{
		Bot: "bot",
		Now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC),
		Tasks: []Task{
			{Title: "Audit the docs", Every: "month", Body: "Check everything."},
			{Title: "Still open", Every: "month"},
			{Title: "Already done", Every: "month"},
		},
		Issues:     []Issue{{Number: 1, Author: "bot", Title: "Still open (2026-11)"}},
		TaskTitles: []string{"Already done (2026-11)", "Audit the docs (2026-10)"},
	}
	ds := Decide(s, Running{})
	if len(ds) != 2 {
		t.Fatalf("decisions = %v", ds)
	}
	want := Decision{Kind: "task", Ref: "Audit the docs (2026-11)", Action: OpenIssue, Body: "Check everything."}
	if !reflect.DeepEqual(ds[0], want) {
		t.Errorf("got %+v, want %+v", ds[0], want)
	}
	// The open task issue is bot-authored but doesn't await sign-off: the
	// owner authorised it by configuring the task.
	if ds[1].Action != SpawnIssue {
		t.Errorf("task issue decision = %+v", ds[1])
	}
}
