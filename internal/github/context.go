package github

import (
	"context"
	"math"
	"slices"

	"github.com/i-am-tom/ratchet/internal/worker"
	"github.com/shurcooL/githubv4"
)

func (c *Client) IssueContext(ctx context.Context, n int, last int64) (worker.IssueContext, error) {
	var q struct {
		Repository struct {
			Issue struct {
				Number    int
				Title     string
				Author    actor
				Body      string
				Comments  struct{ Nodes []comment } `graphql:"comments(last: 100)"`
				SubIssues struct {
					Nodes []struct {
						Number   int
						Title    string
						Author   actor
						Body     string
						State    string
						Comments struct{ Nodes []comment } `graphql:"comments(last: 100)"`
					}
				} `graphql:"subIssues(first: 100)"`
			} `graphql:"issue(number: $number)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"number": githubv4.Int(n),
	}
	if err := c.gql.Query(ctx, &q, vars); err != nil {
		return worker.IssueContext{}, err
	}
	i := q.Repository.Issue
	ic, err := c.issueContext(i.Number, i.Title, i.Author.Login, i.Body, i.Comments.Nodes, last)
	if err != nil {
		return worker.IssueContext{}, err
	}
	for _, sub := range i.SubIssues.Nodes {
		if sub.State != "OPEN" {
			continue
		}
		sc, err := c.issueContext(sub.Number, sub.Title, sub.Author.Login, sub.Body, sub.Comments.Nodes, last)
		if err != nil {
			return worker.IssueContext{}, err
		}
		ic.SubIssues = append(ic.SubIssues, sc)
	}
	return ic, nil
}

func (c *Client) issueContext(n int, title, author, body string, ns []comment, last int64) (worker.IssueContext, error) {
	cs, err := c.contextComments(ns, last)
	if err != nil {
		return worker.IssueContext{}, err
	}
	return worker.IssueContext{Number: n, Title: title, Author: author, Body: body, Comments: cs}, nil
}

func (c *Client) contextComments(ns []comment, last int64) ([]worker.Comment, error) {
	cs, err := toComments(ns)
	if err != nil {
		return nil, err
	}
	var out []worker.Comment
	for _, cm := range cs {
		if cm.ID > last {
			continue
		}
		out = append(out, worker.Comment{
			ID:        cm.ID,
			Author:    cm.Author,
			Body:      cm.Body,
			At:        cm.At,
			Untrusted: !c.trusted(cm.Author),
		})
	}
	return out, nil
}

func (c *Client) PRContext(ctx context.Context, n int, last int64) (worker.PRContext, error) {
	var q struct {
		Repository struct {
			PullRequest struct {
				Number        int
				Title         string
				Author        actor
				Body          string
				BaseRefName   string
				HeadRefName   string
				HeadRefOid    string
				Comments      struct{ Nodes []comment } `graphql:"comments(last: 100)"`
				ReviewThreads struct {
					Nodes []struct {
						ID         string
						IsResolved bool
						Path       string
						Line       *int
						Comments   struct{ Nodes []comment } `graphql:"comments(first: 50)"`
					}
				} `graphql:"reviewThreads(first: 100)"`
				ClosingIssuesReferences struct {
					Nodes []struct {
						Number   int
						Title    string
						Author   actor
						Body     string
						Comments struct{ Nodes []comment } `graphql:"comments(last: 100)"`
					}
				} `graphql:"closingIssuesReferences(first: 25)"`
			} `graphql:"pullRequest(number: $number)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"number": githubv4.Int(n),
	}
	if err := c.gql.Query(ctx, &q, vars); err != nil {
		return worker.PRContext{}, err
	}
	p := q.Repository.PullRequest
	pc := worker.PRContext{
		Number: p.Number,
		Title:  p.Title,
		Author: p.Author.Login,
		Body:   p.Body,
		Base:   p.BaseRefName,
		Head:   p.HeadRefName,
	}
	var err error
	if pc.Comments, err = c.contextComments(p.Comments.Nodes, last); err != nil {
		return worker.PRContext{}, err
	}
	for _, t := range p.ReviewThreads.Nodes {
		if t.IsResolved {
			continue
		}
		cs, err := c.contextComments(t.Comments.Nodes, math.MaxInt64)
		if err != nil {
			return worker.PRContext{}, err
		}
		tc := worker.ThreadContext{ID: t.ID, Path: t.Path, Comments: cs}
		if t.Line != nil {
			tc.Line = *t.Line
		}
		pc.Threads = append(pc.Threads, tc)
	}
	for _, i := range p.ClosingIssuesReferences.Nodes {
		ic, err := c.issueContext(i.Number, i.Title, i.Author.Login, i.Body, i.Comments.Nodes, last)
		if err != nil {
			return worker.PRContext{}, err
		}
		pc.Closes = append(pc.Closes, ic)
	}
	if pc.Diff, err = c.diff(ctx, p.BaseRefName, p.HeadRefOid); err != nil {
		return worker.PRContext{}, err
	}
	if pc.Failures, err = c.failures(ctx, p.HeadRefOid); err != nil {
		return worker.PRContext{}, err
	}
	return pc, nil
}

func (c *Client) trusted(login string) bool {
	return login == c.Owner || login == c.Bot || slices.Contains(c.Trusted, login)
}
