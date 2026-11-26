package github

import (
	"context"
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
	cs, err := toComments(ns)
	if err != nil {
		return worker.IssueContext{}, err
	}
	ic := worker.IssueContext{Number: n, Title: title, Author: author, Body: body}
	for _, cm := range cs {
		if cm.ID > last {
			continue
		}
		ic.Comments = append(ic.Comments, worker.Comment{
			ID:        cm.ID,
			Author:    cm.Author,
			Body:      cm.Body,
			At:        cm.At,
			Untrusted: !c.trusted(cm.Author),
		})
	}
	return ic, nil
}

func (c *Client) trusted(login string) bool {
	return login == c.Owner || login == c.Bot || slices.Contains(c.Trusted, login)
}
