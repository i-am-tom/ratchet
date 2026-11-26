package worker

import (
	"context"
	"time"
)

type Comment struct {
	ID        int64
	Author    string
	Body      string
	At        time.Time
	Untrusted bool
}

type IssueContext struct {
	Number    int
	Title     string
	Author    string
	Body      string
	Comments  []Comment
	SubIssues []IssueContext
}

type Fetcher interface {
	IssueContext(ctx context.Context, n int, last int64) (IssueContext, error)
}
