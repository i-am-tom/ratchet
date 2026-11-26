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
	got, err := c.IssueContext(context.Background(), 50, 1005)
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
