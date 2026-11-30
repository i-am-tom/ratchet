package worker

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

type Output struct {
	Comments      []OutputComment      `json:"comments"`
	Replies       []OutputReply        `json:"replies"`
	IssueBody     string               `json:"issue_body"`
	SubIssues     []OutputSubIssue     `json:"sub_issues"`
	Issues        []OutputSubIssue     `json:"issues"`
	Review        *OutputReview        `json:"review"`
	Description   string               `json:"description"`
	Relationships []OutputRelationship `json:"relationships"`
}

type OutputRelationship struct {
	Type   string `json:"type"`
	Number int    `json:"number"`
}

type OutputReview struct {
	Event    string                `json:"event"`
	Body     string                `json:"body"`
	Comments []OutputReviewComment `json:"comments"`
}

type OutputReviewComment struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Side string `json:"side"`
	Body string `json:"body"`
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
	for _, i := range o.Issues {
		if i.Title == "" {
			return Output{}, errors.New("issue: empty title")
		}
	}
	for _, r := range o.Relationships {
		if r.Type != "blocked-by" && r.Type != "closed-by" {
			return Output{}, fmt.Errorf("relationship: unknown type %q", r.Type)
		}
		if r.Number <= 0 {
			return Output{}, fmt.Errorf("relationship: bad number %d", r.Number)
		}
	}
	if v := o.Review; v != nil {
		switch v.Event {
		case "APPROVE":
		case "REQUEST_CHANGES", "COMMENT":
			if v.Body == "" {
				return Output{}, fmt.Errorf("review: %s needs a body", v.Event)
			}
		default:
			return Output{}, fmt.Errorf("review: unknown event %q", v.Event)
		}
		for _, c := range v.Comments {
			if c.Path == "" || c.Line <= 0 || c.Body == "" {
				return Output{}, fmt.Errorf("review comment on %q line %d: needs path, line and body", c.Path, c.Line)
			}
			if c.Side != "" && c.Side != "LEFT" && c.Side != "RIGHT" {
				return Output{}, fmt.Errorf("review comment on %s: side %q is not LEFT or RIGHT", c.Path, c.Side)
			}
		}
	}
	return o, nil
}
