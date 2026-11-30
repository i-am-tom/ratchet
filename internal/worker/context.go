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

type ThreadContext struct {
	ID       string
	Path     string
	Line     int
	Comments []Comment
}

type CheckFailure struct {
	Name    string
	Log     string
	Summary string
	URL     string
}

type PRContext struct {
	Number   int
	Title    string
	Author   string
	Body     string
	Base     string
	Head     string
	Diff     string
	Comments []Comment
	Threads  []ThreadContext
	Closes   []IssueContext
	Failures []CheckFailure
}

type Fetcher interface {
	IssueContext(ctx context.Context, n int, last time.Time) (IssueContext, error)
	PRContext(ctx context.Context, n int, last time.Time) (PRContext, error)
}
