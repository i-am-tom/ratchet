package github

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
)

func snapshot(t *testing.T, files ...string) (decide.Snapshot, []string) {
	t.Helper()
	srv, bodies := serve(t, append([]string{"viewer.json"}, files...)...)
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s, (*bodies)[1:]
}

func TestSnapshotIssues(t *testing.T) {
	s, bodies := snapshot(t, "issues_1.json", "issues_2.json", "prs_none.json", "merged_none.json")

	want := decide.Snapshot{
		Bot:     "intern-beef",
		Trusted: []string{"owner", "friend"},
		Issues: []decide.Issue{
			{
				Number: 1,
				Author: "owner",
				Body:   "Plain issue",
				Comments: []decide.Comment{
					{ID: 3456789012, Author: "intern-beef", Body: "Question?", At: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
					{ID: 3456789013, Author: "owner", Body: "Answer.", At: time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC)},
				},
			},
			{
				Number:    2,
				Author:    "intern-beef",
				Body:      "Parent",
				SubIssues: []decide.SubIssue{{Number: 3, State: "closed"}, {Number: 4, State: "open"}},
				BlockedBy: []int{5},
				Ready:     true,
				ReadyAt:   time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC),
			},
			{
				Number: 4,
				Author: "friend",
				Body:   "Linked",
				Comments: []decide.Comment{
					{ID: 3456789014, Author: "owner", Body: "Any update?", At: time.Date(2026, 11, 5, 9, 0, 0, 0, time.UTC)},
				},
				PRs: []int{10},
			},
		},
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", s, want)
	}

	if !strings.Contains(bodies[0], `"owner":"acme"`) || !strings.Contains(bodies[0], `"name":"widgets"`) || !strings.Contains(bodies[0], `"cursor":null`) || !strings.Contains(bodies[0], "labels(first: 25)") || !strings.Contains(bodies[0], "timelineItems(last: 100, itemTypes: [LABELED_EVENT])") {
		t.Errorf("first request: %s", bodies[0])
	}
	if !strings.Contains(bodies[1], `"cursor":"Y3Vyc29yOjI="`) {
		t.Errorf("second request: %s", bodies[1])
	}
}
