package github

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/shurcooL/githubv4"
)

type actor struct{ Login string }

type comment struct {
	FullDatabaseID string `graphql:"fullDatabaseId"`
	Author         actor
	Body           string
	CreatedAt      githubv4.DateTime
}

type ref struct {
	Number int
	State  string
}

type refs struct{ Nodes []ref }

type issue struct {
	Number                         int
	Author                         actor
	Title                          string
	Body                           string
	Labels                         struct{ Nodes []struct{ Name string } } `graphql:"labels(first: 25)"`
	Comments                       struct{ Nodes []comment }               `graphql:"comments(last: 100)"`
	SubIssues                      refs                                    `graphql:"subIssues(first: 100)"`
	ClosedByPullRequestsReferences refs                                    `graphql:"closedByPullRequestsReferences(first: 25)"`
	BlockedBy                      refs                                    `graphql:"blockedBy(first: 25)"`
	TimelineItems                  struct {
		Nodes []struct {
			LabeledEvent struct {
				CreatedAt githubv4.DateTime
				Label     struct{ Name string }
			} `graphql:"... on LabeledEvent"`
		}
	} `graphql:"timelineItems(last: 100, itemTypes: [LABELED_EVENT])"`
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   githubv4.String
}

func (c *Client) Snapshot(ctx context.Context) (decide.Snapshot, error) {
	s := decide.Snapshot{Bot: c.Bot, Trusted: c.Trusted, Tasks: c.tasks, Now: time.Now().UTC()}
	if len(c.tasks) > 0 {
		// 31 days covers the longest task period (a month), so every issue
		// opened for a task in the current period is in this list.
		titles, err := c.recentTitles(ctx, s.Now.AddDate(0, 0, -31))
		if err != nil {
			return s, err
		}
		s.TaskTitles = titles
	}
	var q struct {
		Repository struct {
			Issues struct {
				PageInfo pageInfo
				Nodes    []issue
			} `graphql:"issues(states: OPEN, first: 50, after: $cursor)"`
			DefaultBranchRef struct {
				Name   string
				Target struct {
					Commit struct {
						StatusCheckRollup *struct {
							State    string
							Contexts struct {
								Nodes []struct {
									CheckRun struct {
										Name       string
										Conclusion string
									} `graphql:"... on CheckRun"`
								}
							} `graphql:"contexts(first: 100)"`
						}
					} `graphql:"... on Commit"`
				}
			}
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
		s.Default = decide.Branch{Name: q.Repository.DefaultBranchRef.Name}
		if r := q.Repository.DefaultBranchRef.Target.Commit.StatusCheckRollup; r != nil {
			s.Default.CI = ci(r.State)
			for _, n := range r.Contexts.Nodes {
				if n.CheckRun.Conclusion == "FAILURE" {
					s.Default.Check = n.CheckRun.Name
					break
				}
			}
		}
		for _, i := range q.Repository.Issues.Nodes {
			is, err := toIssue(i)
			if err != nil {
				return s, err
			}
			s.Issues = append(s.Issues, is)
		}
		if !q.Repository.Issues.PageInfo.HasNextPage {
			prs, links, err := c.prs(ctx)
			if err != nil {
				return s, err
			}
			s.PRs = prs
			for k, i := range s.Issues {
				for _, n := range links[i.Number] {
					if !slices.Contains(s.Issues[k].PRs, n) {
						s.Issues[k].PRs = append(s.Issues[k].PRs, n)
					}
				}
				for j := range s.PRs {
					if slices.Contains(s.Issues[k].PRs, s.PRs[j].Number) {
						s.PRs[j].Closes = append(s.PRs[j].Closes, s.Issues[k])
					}
				}
			}
			s.Merged, err = c.merged(ctx)
			return s, err
		}
		vars["cursor"] = githubv4.NewString(q.Repository.Issues.PageInfo.EndCursor)
	}
}

func toIssue(i issue) (decide.Issue, error) {
	cs, err := toComments(i.Comments.Nodes)
	if err != nil {
		return decide.Issue{}, err
	}
	is := decide.Issue{Number: i.Number, Author: i.Author.Login, Title: i.Title, Body: i.Body, Comments: cs}
	for _, r := range i.SubIssues.Nodes {
		is.SubIssues = append(is.SubIssues, decide.SubIssue{Number: r.Number, State: strings.ToLower(r.State)})
	}
	for _, l := range i.Labels.Nodes {
		is.Ready = is.Ready || l.Name == "ready"
	}
	for _, n := range i.TimelineItems.Nodes {
		if n.LabeledEvent.Label.Name == "ready" {
			is.ReadyAt = n.LabeledEvent.CreatedAt.Time
		}
	}
	is.PRs = open(i.ClosedByPullRequestsReferences)
	is.BlockedBy = open(i.BlockedBy)
	is.ClosedBy = decide.ParseClosedBy(i.Body)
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
		cs = append(cs, decide.Comment{ID: id, Author: n.Author.Login, Body: n.Body, At: n.CreatedAt.Time})
	}
	return cs, nil
}
