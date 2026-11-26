package worker

import (
	"reflect"
	"testing"
)

func TestParseOutput(t *testing.T) {
	got, err := ParseOutput([]byte(`{
		"comments": [{"number": 7, "body": "hi"}],
		"replies": [{"thread": "RT_1", "body": "done", "resolve": true}]
	}`), []int{7, 8})
	if err != nil {
		t.Fatal(err)
	}
	want := Output{
		Comments: []OutputComment{{Number: 7, Body: "hi"}},
		Replies:  []OutputReply{{Thread: "RT_1", Body: "done", Resolve: true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseOutputIssueEdits(t *testing.T) {
	got, err := ParseOutput([]byte(`{
		"issue_body": "Updated.",
		"sub_issues": [{"title": "One", "body": "A"}]
	}`), []int{7})
	if err != nil {
		t.Fatal(err)
	}
	want := Output{
		IssueBody: "Updated.",
		SubIssues: []OutputSubIssue{{Title: "One", Body: "A"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestParseOutputRejects(t *testing.T) {
	for name, data := range map[string]string{
		"unknown field":    `{"commits": []}`,
		"empty body":       `{"comments": [{"number": 7, "body": ""}]}`,
		"number not given": `{"comments": [{"number": 9, "body": "hi"}]}`,
		"empty thread":     `{"replies": [{"thread": "", "body": "hi"}]}`,
		"empty reply body": `{"replies": [{"thread": "RT_1", "body": ""}]}`,
		"trailing data":    `{} {}`,
		"not json":         `hello`,
		"untitled sub":     `{"sub_issues": [{"title": "", "body": "A"}]}`,
	} {
		if _, err := ParseOutput([]byte(data), []int{7, 8}); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}
