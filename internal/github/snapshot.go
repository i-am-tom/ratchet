package github

import (
	"context"
	"strconv"
	"strings"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/shurcooL/githubv4"
)

type actor struct{ Login string }

type thumbsUp struct {
	Nodes []struct{ User actor }
}

type comment struct {
	FullDatabaseID string `graphql:"fullDatabaseId"`
	Author         actor
	Body           string
	CreatedAt      githubv4.DateTime
	Reactions      thumbsUp `graphql:"reactions(content: THUMBS_UP, first: 25)"`
}

type ref struct {
	Number int
	State  string
}

type refs struct{ Nodes []ref }

type issue struct {
	Number                         int
	Author                         actor
	Body                           string
	Reactions                      thumbsUp                  `graphql:"reactions(content: THUMBS_UP, first: 25)"`
	Comments                       struct{ Nodes []comment } `graphql:"comments(last: 100)"`
	SubIssues                      refs                      `graphql:"subIssues(first: 100)"`
	ClosedByPullRequestsReferences refs                      `graphql:"closedByPullRequestsReferences(first: 25)"`
	BlockedBy                      refs                      `graphql:"blockedBy(first: 25)"`
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   githubv4.String
}

func (c *Client) Snapshot(ctx context.Context) (decide.Snapshot, error) {
	s := decide.Snapshot{Bot: c.Bot, Owner: c.Owner, Trusted: c.Trusted}
	var q struct {
		Repository struct {
			Issues struct {
				PageInfo pageInfo
				Nodes    []issue
			} `graphql:"issues(states: OPEN, first: 50, after: $cursor)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"cursor": (*githubv4.String)(nil),
	}
	for {
		if err := c.gql.Query(ctx, &q, vars); err != nil {
			return s, err
		}
		for _, i := range q.Repository.Issues.Nodes {
			is, err := toIssue(i, c.Owner)
			if err != nil {
				return s, err
			}
			s.Issues = append(s.Issues, is)
		}
		if !q.Repository.Issues.PageInfo.HasNextPage {
			var err error
			if s.PRs, err = c.prs(ctx); err != nil {
				return s, err
			}
			s.Merged, err = c.merged(ctx)
			return s, err
		}
		vars["cursor"] = githubv4.NewString(q.Repository.Issues.PageInfo.EndCursor)
	}
}

func toIssue(i issue, owner string) (decide.Issue, error) {
	cs, err := toComments(i.Comments.Nodes)
	if err != nil {
		return decide.Issue{}, err
	}
	is := decide.Issue{Number: i.Number, Author: i.Author.Login, Body: i.Body, Comments: cs}
	for _, r := range i.SubIssues.Nodes {
		is.SubIssues = append(is.SubIssues, decide.SubIssue{Number: r.Number, State: strings.ToLower(r.State)})
	}
	for _, r := range i.Reactions.Nodes {
		is.OwnerThumbsUp = is.OwnerThumbsUp || r.User.Login == owner
	}
	is.PRs = open(i.ClosedByPullRequestsReferences)
	is.BlockedBy = open(i.BlockedBy)
	return is, nil
}

func open(rs refs) []int {
	var ns []int
	for _, r := range rs.Nodes {
		if r.State == "OPEN" {
			ns = append(ns, r.Number)
		}
	}
	return ns
}

func toComments(ns []comment) ([]decide.Comment, error) {
	var cs []decide.Comment
	for _, n := range ns {
		id, err := strconv.ParseInt(n.FullDatabaseID, 10, 64)
		if err != nil {
			return nil, err
		}
		c := decide.Comment{ID: id, Author: n.Author.Login, Body: n.Body, At: n.CreatedAt.Time}
		for _, r := range n.Reactions.Nodes {
			c.ThumbsUp = append(c.ThumbsUp, r.User.Login)
		}
		cs = append(cs, c)
	}
	return cs, nil
}
