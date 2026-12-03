package github

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/worker"
)

func TestIssueContext(t *testing.T) {
	srv, bodies := serve(t, "viewer.json", "issue_context.json")
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.IssueContext(context.Background(), 50, time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := worker.IssueContext{
		Number: 50,
		Title:  "Parent issue",
		Author: "owner",
		Body:   "Top-level description",
		Comments: []worker.Comment{
			{ID: 1000, Author: "owner", Body: "First.", At: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
			{ID: 1005, Author: "rando", Body: "Drive-by.", At: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC), Untrusted: true},
		},
		SubIssues: []worker.IssueContext{{
			Number:   51,
			Title:    "Child",
			Author:   "intern-beef",
			Body:     "Part of #50",
			Comments: []worker.Comment{{ID: 1003, Author: "friend", Body: "A note.", At: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
	if req := (*bodies)[1]; !strings.Contains(req, "issue(number: $number)") || !strings.Contains(req, `"number":50`) {
		t.Errorf("request: %s", req)
	}
}

func TestPRContext(t *testing.T) {
	srv, bodies := serve(t, "viewer.json", "pr_context.json", "pr_context.diff", "check_runs_none.json")
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.PRContext(context.Background(), 12, time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	want := worker.PRContext{
		Number: 12,
		Title:  "Fix the widget",
		Author: "intern-beef",
		Body:   "Closes #7",
		Base:   "main",
		Head:   "claude/issue-7-widget",
		Diff:   "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n package a\n+var added = true\n",
		Comments: []worker.Comment{
			{ID: 1004, Author: "owner", Body: "Fix this.", At: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)},
		},
		Review: worker.ReviewContext{Author: "intern-beef", Body: "Verdict: REQUEST_CHANGES\n\nSplit this function."},
		Threads: []worker.ThreadContext{{
			ID:   "RT_open",
			Path: "a.go",
			Line: 3,
			Comments: []worker.Comment{
				{ID: 2000, Author: "rando", Body: "Rename it.", At: time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC), Untrusted: true},
			},
		}},
		Closes: []worker.IssueContext{{
			Number:   7,
			Title:    "Widget is broken",
			Author:   "owner",
			Body:     "Fix it.",
			Comments: []worker.Comment{{ID: 1000, Author: "owner", Body: "Please.", At: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)}},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got:\n%+v\nwant:\n%+v", got, want)
	}
	if req := (*bodies)[1]; !strings.Contains(req, "pullRequest(number: $number)") || !strings.Contains(req, `"number":12`) {
		t.Errorf("request: %s", req)
	}
	if req := (*bodies)[1]; !strings.Contains(req, "comments(last: 50)") || strings.Contains(req, "comments(first:") {
		t.Errorf("thread comments must use the same newest-first window as the snapshot: %s", req)
	}
	if req := (*bodies)[2]; !strings.Contains(req, "/compare/main...abc123") {
		t.Errorf("diff request: %s", req)
	}
}
