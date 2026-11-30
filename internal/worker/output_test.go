package worker

import (
	"reflect"
	"testing"
)

func TestParseOutput(t *testing.T) {
	got, err := ParseOutput([]byte(`{
		"comments": [{"number": 7, "body": "hi"}],
		"replies": [{"thread": "RT_1", "body": "done", "resolve": true}],
		"relationships": [{"type": "blocked-by", "number": 9}, {"type": "closed-by", "number": 11}]
	}`), []int{7, 8})
	if err != nil {
		t.Fatal(err)
	}
	want := Output{
		Comments:      []OutputComment{{Number: 7, Body: "hi"}},
		Replies:       []OutputReply{{Thread: "RT_1", Body: "done", Resolve: true}},
		Relationships: []OutputRelationship{{Type: "blocked-by", Number: 9}, {Type: "closed-by", Number: 11}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseOutputIssueEdits(t *testing.T) {
	got, err := ParseOutput([]byte(`{
		"issue_body": "Updated.",
		"sub_issues": [{"title": "One", "body": "A"}],
		"issues": [{"title": "Follow-up", "body": "Found in #7."}]
	}`), []int{7})
	if err != nil {
		t.Fatal(err)
	}
	want := Output{
		IssueBody: "Updated.",
		SubIssues: []OutputSubIssue{{Title: "One", Body: "A"}},
		Issues:    []OutputSubIssue{{Title: "Follow-up", Body: "Found in #7."}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseOutputReview(t *testing.T) {
	got, err := ParseOutput([]byte(`{
		"review": {
			"event": "REQUEST_CHANGES",
			"body": "Not yet.",
			"comments": [{"path": "a.go", "line": 3, "body": "Rename."}, {"path": "b.go", "line": 9, "side": "LEFT", "body": "Keep this."}]
		}
	}`), []int{7})
	if err != nil {
		t.Fatal(err)
	}
	want := Output{Review: &OutputReview{
		Event: "REQUEST_CHANGES",
		Body:  "Not yet.",
		Comments: []OutputReviewComment{
			{Path: "a.go", Line: 3, Body: "Rename."},
			{Path: "b.go", Line: 9, Side: "LEFT", Body: "Keep this."},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if _, err := ParseOutput([]byte(`{"review": {"event": "APPROVE"}}`), []int{7}); err != nil {
		t.Errorf("bodiless APPROVE: %v", err)
	}
}

func TestParseOutputRejects(t *testing.T) {
	for name, data := range map[string]string{
		"unknown field":        `{"commits": []}`,
		"empty body":           `{"comments": [{"number": 7, "body": ""}]}`,
		"number not given":     `{"comments": [{"number": 9, "body": "hi"}]}`,
		"empty thread":         `{"replies": [{"thread": "", "body": "hi"}]}`,
		"empty reply body":     `{"replies": [{"thread": "RT_1", "body": ""}]}`,
		"trailing data":        `{} {}`,
		"not json":             `hello`,
		"untitled sub":         `{"sub_issues": [{"title": "", "body": "A"}]}`,
		"untitled issue":       `{"issues": [{"title": "", "body": "A"}]}`,
		"unknown review event": `{"review": {"event": "MERGE", "body": "x"}}`,
		"bodiless changes":     `{"review": {"event": "REQUEST_CHANGES"}}`,
		"pathless comment":     `{"review": {"event": "APPROVE", "comments": [{"line": 3, "body": "x"}]}}`,
		"lineless comment":     `{"review": {"event": "APPROVE", "comments": [{"path": "a.go", "body": "x"}]}}`,
		"bodiless comment":     `{"review": {"event": "APPROVE", "comments": [{"path": "a.go", "line": 3}]}}`,
		"bad side":             `{"review": {"event": "APPROVE", "comments": [{"path": "a.go", "line": 3, "side": "UP", "body": "x"}]}}`,
		"unknown relationship": `{"relationships": [{"type": "related-to", "number": 9}]}`,
		"numberless block":     `{"relationships": [{"type": "blocked-by"}]}`,
		"numberless close":     `{"relationships": [{"type": "closed-by"}]}`,
	} {
		if _, err := ParseOutput([]byte(data), []int{7, 8}); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
