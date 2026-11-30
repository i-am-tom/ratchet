package github

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
)

func at(day, hour int) time.Time {
	return time.Date(2026, 11, day, hour, 0, 0, 0, time.UTC)
}

func TestSnapshotPRs(t *testing.T) {
	s, bodies := snapshot(t, "issues_none.json", "prs_1.json", "prs_2.json", "compare_behind.json", "merged_none.json")

	want := []decide.PR{
		{
			Number:    10,
			Author:    "intern-beef",
			Draft:     true,
			Base:      "main",
			Head:      "claude/issue-1-green",
			SHA:       "1111111111111111111111111111111111111111",
			CI:        "success",
			Mergeable: "yes",
			Behind:    true,
			Reviews:   []decide.Review{{ID: 501, Commit: "1111111111111111111111111111111111111111", Author: "owner", State: "APPROVED", At: at(2, 9)}},
			Comments:  []decide.Comment{{ID: 3456789100, Author: "owner", Body: "Looks good", At: at(2, 8)}},
		},
		{
			Number:    11,
			Author:    "intern-beef",
			Base:      "claude/issue-1-green",
			Head:      "claude/issue-2-red",
			SHA:       "2222222222222222222222222222222222222222",
			CI:        "failure",
			Mergeable: "no",
		},
		{
			Number:    12,
			Author:    "friend",
			Base:      "main",
			Head:      "feature",
			SHA:       "3333333333333333333333333333333333333333",
			CI:        "pending",
			Mergeable: "unknown",
			Reviews: []decide.Review{
				{ID: 502, Commit: "0000000000000000000000000000000000000000", Author: "owner", State: "CHANGES_REQUESTED", At: at(3, 9)},
				{ID: 503, Author: "intern-beef", State: "PENDING"},
			},
			Threads: []decide.Thread{
				{Resolved: true, Comments: []decide.Comment{
					{ID: 3456789200, Author: "owner", Body: "Typo", At: at(3, 9)},
					{ID: 3456789201, Author: "intern-beef", Body: "Fixed", At: at(3, 10)},
				}},
				{Resolved: false, Comments: []decide.Comment{
					{ID: 3456789202, Author: "owner", Body: "Why?", At: at(3, 11)},
				}},
			},
		},
		{
			Number:    13,
			Author:    "intern-beef",
			Draft:     true,
			Base:      "main",
			Head:      "claude/issue-3-new",
			SHA:       "4444444444444444444444444444444444444444",
			CI:        "pending",
			Mergeable: "yes",
		},
	}
	if !reflect.DeepEqual(s.PRs, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", s.PRs, want)
	}
	if !strings.Contains(bodies[2], `"cursor":"Y3Vyc29yOjI="`) {
		t.Errorf("second PR request: %s", bodies[2])
	}
	if !strings.Contains(bodies[3], "GET /repos/acme/widgets/compare/main...1111111111111111111111111111111111111111?per_page=1 ") {
		t.Errorf("compare request: %s", bodies[3])
	}
}

func TestToPRClosedBy(t *testing.T) {
	d, err := toPR(pr{Number: 10, Body: "Stuff\n\nClosed by #9"})
	if err != nil || !reflect.DeepEqual(d.ClosedBy, []int{9}) {
		t.Errorf("ClosedBy = %v, err = %v", d.ClosedBy, err)
	}
}

func TestCI(t *testing.T) {
	for state, want := range map[string]string{
		"SUCCESS":  "success",
		"FAILURE":  "failure",
		"ERROR":    "failure",
		"PENDING":  "pending",
		"EXPECTED": "pending",
	} {
		if got := ci(state); got != want {
			t.Errorf("ci(%q) = %q, want %q", state, got, want)
		}
	}
}

func TestClosesBody(t *testing.T) {
	for body, want := range map[string][]int{
		"Closes #4":                           {4},
		"fixed #1, RESOLVES #2 and close #3":  {1, 2, 3},
		"Fixes #5\nResolved #6. Closed #7":    {5, 6, 7},
		"closes #8 and Closes #8":             {8},
		"See #4":                              nil,
		"closes acme/other#5":                 nil,
		"closes #12a":                         nil,
		"encloses #6, prefixes #7, fixing #8": nil,
	} {
		if got := closes(body, nil, "acme/widgets"); !reflect.DeepEqual(got, want) {
			t.Errorf("closes(%q) = %v, want %v", body, got, want)
		}
	}
}

func TestSnapshotLinksClosingPRs(t *testing.T) {
	s, _ := snapshot(t, "issues_2.json", "prs_closing.json", "merged_none.json")
	if got := s.Issues[0].PRs; !reflect.DeepEqual(got, []int{10, 12}) {
		t.Errorf("issue #4 PRs = %v, want [10 12]", got)
	}
	for _, p := range s.PRs {
		var want []decide.Issue
		if p.Number == 10 || p.Number == 12 {
			want = []decide.Issue{s.Issues[0]}
		}
		if !reflect.DeepEqual(p.Closes, want) {
			t.Errorf("PR #%d Closes = %+v, want %+v", p.Number, p.Closes, want)
		}
	}
	for _, d := range decide.Decide(s, decide.Running{}) {
		if d.Kind == "pr" && d.Number == 12 && (d.Action != "spawn PR worker" || d.Detail != "new comment") {
			t.Errorf("PR #12 decision = %s", d)
		}
	}
}
