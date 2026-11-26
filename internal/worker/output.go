package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

type Output struct {
	Comments  []OutputComment  `json:"comments"`
	Replies   []OutputReply    `json:"replies"`
	IssueBody string           `json:"issue_body"`
	SubIssues []OutputSubIssue `json:"sub_issues"`
}

type OutputSubIssue struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

type OutputComment struct {
	Number int    `json:"number"`
	Body   string `json:"body"`
}

type OutputReply struct {
	Thread  string `json:"thread"`
	Body    string `json:"body"`
	Resolve bool   `json:"resolve"`
}

func ParseOutput(data []byte, given []int) (Output, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var o Output
	if err := dec.Decode(&o); err != nil {
		return Output{}, err
	}
	if dec.More() {
		return Output{}, errors.New("trailing data after JSON object")
	}
	for _, c := range o.Comments {
		if c.Body == "" {
			return Output{}, fmt.Errorf("comment on #%d: empty body", c.Number)
		}
		if !slices.Contains(given, c.Number) {
			return Output{}, fmt.Errorf("comment on #%d: not a number this worker was given %v", c.Number, given)
		}
	}
	for _, r := range o.Replies {
		if r.Thread == "" {
			return Output{}, errors.New("reply: empty thread ID")
		}
		if r.Body == "" {
			return Output{}, fmt.Errorf("reply to %s: empty body", r.Thread)
		}
	}
	for _, sub := range o.SubIssues {
		if sub.Title == "" {
			return Output{}, errors.New("sub-issue: empty title")
		}
	}
	return o, nil
}
