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

type ReviewContext struct {
	Author    string
	Body      string
	Untrusted bool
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
	Review   ReviewContext
	Threads  []ThreadContext
	Closes   []IssueContext
	Failures []CheckFailure
}

type Fetcher interface {
	IssueContext(ctx context.Context, n int, last time.Time) (IssueContext, error)
	PRContext(ctx context.Context, n int, last time.Time) (PRContext, error)
}

func (ic IssueContext) lastComment() time.Time {
	t := lastComment(ic.Comments)
	for _, sub := range ic.SubIssues {
		t = later(t, sub.lastComment())
	}
	return t
}

func (pc PRContext) lastComment() time.Time {
	t := lastComment(pc.Comments)
	for _, th := range pc.Threads {
		t = later(t, lastComment(th.Comments))
	}
	for _, i := range pc.Closes {
		t = later(t, i.lastComment())
	}
	return t
}

func lastComment(cs []Comment) time.Time {
	var t time.Time
	for _, c := range cs {
		t = later(t, c.At)
	}
	return t
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
