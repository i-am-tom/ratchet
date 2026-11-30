package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/worker"
)

func (c *Client) do(ctx context.Context, method, path string, body any) error {
	_, err := c.send(ctx, method, path, "application/vnd.github+json", body)
	return err
}

func (c *Client) send(ctx context.Context, method, path, accept string, body any) ([]byte, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.rest+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, data)
	}
	return data, err
}

func (c *Client) diff(ctx context.Context, base, sha string) (string, error) {
	b, err := c.send(ctx, http.MethodGet, "/compare/"+base+"..."+sha, "application/vnd.github.diff", nil)
	var keep []string
	for _, l := range strings.Split(string(b), "\n") {
		if !strings.HasPrefix(l, "index ") && !strings.HasPrefix(l, "@@") {
			keep = append(keep, l)
		}
	}
	return strings.Join(keep, "\n"), err
}

func (c *Client) RequestReReview(ctx context.Context, n int, review int64, from, to string) error {
	err := c.do(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/reviews/%d/dismissals", n, review), map[string]string{
		"event":   "DISMISS",
		"message": "The diff changed since this approval.",
	})
	if err != nil {
		return err
	}
	err = c.do(ctx, http.MethodPost, fmt.Sprintf("/pulls/%d/requested_reviewers", n), map[string][]string{"reviewers": c.Trusted})
	if err != nil {
		return err
	}
	body := fmt.Sprintf("The diff changed after your approval (%s...%s), so I dismissed it and re-requested your review.%s", from, to, c.footer)
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/comments", n), map[string]string{"body": body})
}

func (c *Client) MergeStacked(ctx context.Context, n int, sha string) error {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/merge-async", n), map[string]string{
		"sha":          sha,
		"merge_method": "merge",
		"merge_action": "direct_merge",
	})
}

func (c *Client) UpdateBranch(ctx context.Context, n int, sha string) error {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/update-branch", n), map[string]string{"expected_head_sha": sha})
}

func (c *Client) DeleteBranch(ctx context.Context, branch string) error {
	return c.do(ctx, http.MethodDelete, "/git/refs/heads/"+branch, nil)
}

func (c *Client) Retarget(ctx context.Context, n int, base string) error {
	err := c.do(ctx, http.MethodPatch, fmt.Sprintf("/pulls/%d", n), map[string]string{"base": base})
	if err != nil && strings.Contains(err.Error(), "422") && strings.Contains(err.Error(), "part of a stack") {
		return decide.ErrNativeStack
	}
	return err
}

func (c *Client) EditIssueBody(ctx context.Context, n int, body string) error {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/issues/%d", n), map[string]string{"body": body})
}

func (c *Client) RemoveReady(ctx context.Context, n int) error {
	err := c.do(ctx, http.MethodDelete, fmt.Sprintf("/issues/%d/labels/ready", n), nil)
	if err != nil && strings.Contains(err.Error(), "404") {
		return nil
	}
	return err
}

func (c *Client) CreateSubIssue(ctx context.Context, parent int, title, body string) (int, error) {
	full := fmt.Sprintf("Part of #%d\n\n%s%s", parent, body, c.footer)
	b, err := c.send(ctx, http.MethodPost, "/issues", "application/vnd.github+json", map[string]any{"title": title, "body": full, "labels": []string{"ready"}})
	if err != nil {
		return 0, err
	}
	var r struct {
		ID     int64
		Number int
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return 0, err
	}
	return r.Number, c.do(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/sub_issues", parent), map[string]int64{"sub_issue_id": r.ID})
}

type restIssue struct {
	ID          int64     `json:"id"`
	Body        string    `json:"body"`
	PullRequest *struct{} `json:"pull_request"`
}

func (c *Client) getIssue(ctx context.Context, n int) (restIssue, error) {
	var r restIssue
	b, err := c.send(ctx, http.MethodGet, fmt.Sprintf("/issues/%d", n), "application/vnd.github+json", nil)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(b, &r)
}

func (c *Client) AddBlockedBy(ctx context.Context, n, blocker int) error {
	r, err := c.getIssue(ctx, blocker)
	if err != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/dependencies/blocked_by", n), map[string]int64{"issue_id": r.ID})
}

func (c *Client) AddClosedBy(ctx context.Context, n, target int) error {
	r, err := c.getIssue(ctx, n)
	if err != nil {
		return err
	}
	if slices.Contains(decide.ParseClosedBy(r.Body), target) {
		return nil
	}
	body := strings.TrimSpace(r.Body + "\n\n" + decide.ClosedByTrailer(target))
	if err := c.do(ctx, http.MethodPatch, fmt.Sprintf("/issues/%d", n), map[string]string{"body": body}); err != nil {
		return err
	}
	if r.PullRequest != nil {
		return nil
	}
	t, err := c.getIssue(ctx, target)
	if err != nil || t.PullRequest != nil {
		return err
	}
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/dependencies/blocked_by", n), map[string]int64{"issue_id": t.ID})
}

func (c *Client) CloseRedundant(ctx context.Context, n int, target string) error {
	body := target + " is resolved, so this is no longer needed." + c.footer
	if err := c.do(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/comments", n), map[string]string{"body": body}); err != nil {
		return err
	}
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/issues/%d", n), map[string]string{"state": "closed"})
}

func (c *Client) CreatePR(ctx context.Context, head, base, title, body string) error {
	return c.do(ctx, http.MethodPost, "/pulls", map[string]any{
		"title": title,
		"head":  head,
		"base":  base,
		"body":  body + c.footer,
		"draft": true,
	})
}

func (c *Client) EditPRBody(ctx context.Context, n int, body string) error {
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/pulls/%d", n), map[string]string{"body": body + c.footer})
}

func (c *Client) EnsureBodyCloses(ctx context.Context, head string, n int) error {
	b, err := c.send(ctx, http.MethodGet, "/pulls?head="+c.owner+":"+head, "application/vnd.github+json", nil)
	if err != nil {
		return err
	}
	var prs []struct {
		Number int
		Body   string
	}
	if err := json.Unmarshal(b, &prs); err != nil {
		return err
	}
	if len(prs) == 0 {
		return fmt.Errorf("no open PR with head %s", head)
	}
	closes := fmt.Sprintf("Closes #%d", n)
	if strings.Contains(prs[0].Body, closes) {
		return nil
	}
	body := strings.TrimSpace(prs[0].Body + "\n\n" + closes)
	return c.do(ctx, http.MethodPatch, fmt.Sprintf("/pulls/%d", prs[0].Number), map[string]string{"body": body})
}

// recentTitles lists the titles of issues the bot opened or updated since t,
// whether open or closed.
func (c *Client) recentTitles(ctx context.Context, t time.Time) ([]string, error) {
	var titles []string
	for page := 1; ; page++ {
		path := fmt.Sprintf("/issues?state=all&creator=%s&since=%s&per_page=100&page=%d", c.Bot, t.Format(time.RFC3339), page)
		b, err := c.send(ctx, http.MethodGet, path, "application/vnd.github+json", nil)
		if err != nil {
			return nil, err
		}
		var issues []struct {
			Title       string    `json:"title"`
			PullRequest *struct{} `json:"pull_request"`
		}
		if err := json.Unmarshal(b, &issues); err != nil {
			return nil, err
		}
		for _, i := range issues {
			if i.PullRequest == nil {
				titles = append(titles, i.Title)
			}
		}
		if len(issues) < 100 {
			return titles, nil
		}
	}
}

func (c *Client) OpenIssue(ctx context.Context, title, body string) (int, error) {
	b, err := c.send(ctx, http.MethodPost, "/issues", "application/vnd.github+json", map[string]string{"title": title, "body": body + c.footer})
	if err != nil {
		return 0, err
	}
	var r struct{ Number int }
	return r.Number, json.Unmarshal(b, &r)
}

func (c *Client) CreateReview(ctx context.Context, n int, event, body string, comments []worker.OutputReviewComment) error {
	payload := map[string]any{"event": event, "body": body + c.footer}
	cs := make([]map[string]any, len(comments))
	for i, cm := range comments {
		cs[i] = map[string]any{"path": cm.Path, "line": cm.Line, "side": "RIGHT", "body": cm.Body}
		if cm.Side != "" {
			cs[i]["side"] = cm.Side
		}
	}
	if len(cs) > 0 {
		payload["comments"] = cs
	}
	err := c.do(ctx, http.MethodPost, fmt.Sprintf("/pulls/%d/reviews", n), payload)
	if err != nil && event != "COMMENT" && strings.Contains(err.Error(), "own pull request") {
		payload["event"] = "COMMENT"
		payload["body"] = "Verdict: " + event + "\n\n" + body + c.footer
		return c.do(ctx, http.MethodPost, fmt.Sprintf("/pulls/%d/reviews", n), payload)
	}
	return err
}

func (c *Client) Comment(ctx context.Context, n int, body string) (int64, error) {
	b, err := c.send(ctx, http.MethodPost, fmt.Sprintf("/issues/%d/comments", n), "application/vnd.github+json", map[string]string{"body": body + c.footer})
	if err != nil {
		return 0, err
	}
	var r struct{ ID int64 }
	return r.ID, json.Unmarshal(b, &r)
}
