package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/shurcooL/githubv4"
)

type pr struct {
	Number      int
	Author      actor
	Title       string
	IsDraft     bool
	BaseRefName string
	HeadRefName string
	HeadRefOid  string
	Mergeable   string
	Body        string
	Closing     struct{ Nodes []closer } `graphql:"closingIssuesReferences(first: 25)"`
	Commits     struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup *struct{ State string }
			}
		}
	} `graphql:"commits(last: 1)"`
	Reviews struct {
		Nodes []struct {
			FullDatabaseID string `graphql:"fullDatabaseId"`
			Author         actor
			State          string
			Body           string
			SubmittedAt    *githubv4.DateTime
			Commit         *struct{ Oid string }
		}
	} `graphql:"reviews(last: 100)"`
	Comments      struct{ Nodes []comment } `graphql:"comments(last: 100)"`
	ReviewThreads struct {
		Nodes []struct {
			IsResolved bool
			Comments   struct{ Nodes []comment } `graphql:"comments(last: 50)"`
		}
	} `graphql:"reviewThreads(first: 100)"`
}

var closing = regexp.MustCompile(`(?i)\b(?:close[sd]?|fix(?:e[sd])?|resolve[sd]?) #(\d+)\b`)

type closer struct {
	Number     int
	Repository struct{ NameWithOwner string }
}

func closes(body string, nodes []closer, repo string) []int {
	var ns []int
	for _, n := range nodes {
		if strings.EqualFold(n.Repository.NameWithOwner, repo) {
			ns = append(ns, n.Number)
		}
	}
	for _, m := range closing.FindAllStringSubmatch(body, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil && !slices.Contains(ns, n) {
			ns = append(ns, n)
		}
	}
	return ns
}

func (c *Client) prs(ctx context.Context) ([]decide.PR, map[int][]int, error) {
	var ps []decide.PR
	links := map[int][]int{}
	var q struct {
		Repository struct {
			PullRequests struct {
				PageInfo pageInfo
				Nodes    []pr
			} `graphql:"pullRequests(states: OPEN, first: 3, after: $cursor)"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{
		"owner":  githubv4.String(c.owner),
		"name":   githubv4.String(c.name),
		"cursor": (*githubv4.String)(nil),
	}
	for {
		if err := c.gql.Query(ctx, &q, vars); err != nil {
			return ps, links, err
		}
		for _, p := range q.Repository.PullRequests.Nodes {
			d, err := toPR(p)
			if err != nil {
				return ps, links, err
			}
			ps = append(ps, d)
			for _, n := range closes(p.Body, p.Closing.Nodes, c.owner+"/"+c.name) {
				links[n] = append(links[n], p.Number)
			}
		}
		if !q.Repository.PullRequests.PageInfo.HasNextPage {
			break
		}
		vars["cursor"] = githubv4.NewString(q.Repository.PullRequests.PageInfo.EndCursor)
	}
	for i := range ps {
		if err := c.behind(ctx, &ps[i]); err != nil {
			return ps, links, err
		}
		if err := c.stale(ctx, &ps[i], ps); err != nil {
			return ps, links, err
		}
	}
	return ps, links, nil
}

func (c *Client) behind(ctx context.Context, p *decide.PR) error {
	approved := slices.ContainsFunc(p.Reviews, func(r decide.Review) bool {
		return slices.Contains(c.Trusted, r.Author) && r.State == "APPROVED"
	})
	if p.CI != "success" || p.Mergeable != "yes" || !approved {
		return nil
	}
	b, err := c.send(ctx, http.MethodGet, fmt.Sprintf("/compare/%s...%s?per_page=1", p.Base, p.SHA), "application/vnd.github+json", nil)
	if err != nil {
		return err
	}
	var r struct {
		BehindBy int `json:"behind_by"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return err
	}
	p.Behind = r.BehindBy > 0
	return nil
}

func toPR(p pr) (decide.PR, error) {
	cs, err := toComments(p.Comments.Nodes)
	if err != nil {
		return decide.PR{}, err
	}
	d := decide.PR{
		Number:    p.Number,
		Author:    p.Author.Login,
		Title:     p.Title,
		Draft:     p.IsDraft,
		Base:      p.BaseRefName,
		Head:      p.HeadRefName,
		SHA:       p.HeadRefOid,
		CI:        "pending",
		Mergeable: mergeable(p.Mergeable),
		Comments:  cs,
		ClosedBy:  decide.ParseClosedBy(p.Body),
	}
	if n := p.Commits.Nodes; len(n) == 1 && n[0].Commit.StatusCheckRollup != nil {
		d.CI = ci(n[0].Commit.StatusCheckRollup.State)
	}
	for _, r := range p.Reviews.Nodes {
		id, err := strconv.ParseInt(r.FullDatabaseID, 10, 64)
		if err != nil {
			return decide.PR{}, err
		}
		rv := decide.Review{ID: id, Author: r.Author.Login, State: r.State, Body: r.Body}
		if r.Commit != nil {
			rv.Commit = r.Commit.Oid
		}
		if r.SubmittedAt != nil {
			rv.At = r.SubmittedAt.Time
		}
		d.Reviews = append(d.Reviews, rv)
	}
	for _, t := range p.ReviewThreads.Nodes {
		cs, err := toComments(t.Comments.Nodes)
		if err != nil {
			return decide.PR{}, err
		}
		d.Threads = append(d.Threads, decide.Thread{Resolved: t.IsResolved, Comments: cs})
	}
	return d, nil
}

func (c *Client) stale(ctx context.Context, p *decide.PR, ps []decide.PR) error {
	for i, r := range p.Reviews {
		if !slices.Contains(c.Trusted, r.Author) || r.State != "APPROVED" || r.Commit == "" || r.Commit == p.SHA {
			continue
		}
		up := above(ps, p.Head)
		heads, hmerged, err := c.history(ctx, p.SHA)
		if err != nil {
			return err
		}
		k, err := c.base(ctx, p.Number, p.SHA, heads, hmerged, up, nil)
		if err != nil {
			return err
		}
		head, err := c.diff(ctx, heads[k].Oid, p.SHA)
		if err != nil {
			return err
		}
		patches := make([]string, k)
		if k == 1 {
			patches[0] = head
		}
		match := func(patch string) (bool, error) {
			for j := range patches {
				if patches[j] == "" {
					var err error
					if patches[j], err = c.diff(ctx, heads[j+1].Oid, heads[j].Oid); err != nil {
						return false, err
					}
				}
				if patches[j] == patch {
					return true, nil
				}
			}
			return false, nil
		}
		olds, omerged, err := c.history(ctx, r.Commit)
		if err != nil {
			return err
		}
		b, err := c.base(ctx, p.Number, r.Commit, olds, omerged, up, match)
		if err != nil {
			return err
		}
		old, err := c.diff(ctx, olds[b].Oid, r.Commit)
		if err != nil {
			return err
		}
		p.Reviews[i].DiffChanged = old != head
	}
	return nil
}

// above returns the numbers of open PRs stacked, transitively, on head.
func above(ps []decide.PR, head string) map[int]bool {
	heads := map[string]bool{head: true}
	up := map[int]bool{}
	for grew := true; grew; {
		grew = false
		for _, p := range ps {
			if heads[p.Base] && !up[p.Number] {
				up[p.Number], heads[p.Head], grew = true, true, true
			}
		}
	}
	return up
}

type histNode struct {
	Oid                    string
	AssociatedPullRequests struct {
		Nodes []struct{ Number int }
	} `graphql:"associatedPullRequests(first: 10)"`
}

func (c *Client) history(ctx context.Context, oid string) ([]histNode, map[string]bool, error) {
	var q struct {
		Repository struct {
			Object struct {
				Commit struct {
					History struct {
						Nodes []histNode
					} `graphql:"history(first: 100)"`
				} `graphql:"... on Commit"`
			} `graphql:"object(oid: $oid)"`
			DefaultBranchRef struct {
				Target struct {
					Commit struct {
						History struct {
							Nodes []struct{ Oid string }
						} `graphql:"history(first: 100)"`
					} `graphql:"... on Commit"`
				}
			}
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{
		"owner": githubv4.String(c.owner),
		"name":  githubv4.String(c.name),
		"oid":   githubv4.GitObjectID(oid),
	}
	if err := c.gql.Query(ctx, &q, vars); err != nil {
		return nil, nil, err
	}
	merged := map[string]bool{}
	for _, node := range q.Repository.DefaultBranchRef.Target.Commit.History.Nodes {
		merged[node.Oid] = true
	}
	return q.Repository.Object.Commit.History.Nodes, merged, nil
}

func (c *Client) base(ctx context.Context, n int, oid string, nodes []histNode, merged map[string]bool, up map[int]bool, ownPatch func(string) (bool, error)) (int, error) {
	for i, node := range nodes {
		own := !merged[node.Oid]
		for _, r := range node.AssociatedPullRequests.Nodes {
			own = own && (r.Number == n || up[r.Number])
		}
		if own && ownPatch != nil && len(node.AssociatedPullRequests.Nodes) == 0 && i+1 < len(nodes) {
			patch, err := c.diff(ctx, nodes[i+1].Oid, node.Oid)
			if err != nil {
				return 0, err
			}
			if own, err = ownPatch(patch); err != nil {
				return 0, err
			}
		}
		if !own {
			return i, nil
		}
	}
	return 0, fmt.Errorf("no base point for %s within 100 commits of PR #%d", oid, n)
}

func ci(state string) string {
	switch state {
	case "SUCCESS":
		return "success"
	case "FAILURE", "ERROR":
		return "failure"
	}
	return "pending"
}

func mergeable(state string) string {
	switch state {
	case "MERGEABLE":
		return "yes"
	case "CONFLICTING":
		return "no"
	}
	return "unknown"
}

func (c *Client) merged(ctx context.Context) ([]decide.PR, error) {
	var q struct {
		Repository struct {
			PullRequests struct {
				Nodes []struct {
					Number      int
					Author      actor
					Body        string
					BaseRefName string
					HeadRefName string
					HeadRef     *struct{ Name string }
					Closing     struct{ Nodes []closer } `graphql:"closingIssuesReferences(first: 25)"`
				}
			} `graphql:"pullRequests(states: MERGED, first: 20, orderBy: {field: UPDATED_AT, direction: DESC})"`
		} `graphql:"repository(owner: $owner, name: $name)"`
	}
	vars := map[string]any{"owner": githubv4.String(c.owner), "name": githubv4.String(c.name)}
	if err := c.gql.Query(ctx, &q, vars); err != nil {
		return nil, err
	}
	var ps []decide.PR
	for _, p := range q.Repository.PullRequests.Nodes {
		if p.HeadRef == nil {
			continue
		}
		d := decide.PR{Number: p.Number, Author: p.Author.Login, Base: p.BaseRefName, Head: p.HeadRefName}
		for _, n := range closes(p.Body, p.Closing.Nodes, c.owner+"/"+c.name) {
			d.Closes = append(d.Closes, decide.Issue{Number: n})
		}
		ps = append(ps, d)
	}
	return ps, nil
}
