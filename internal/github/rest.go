package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

func (c *Client) do(ctx context.Context, method, path string, body any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.rest+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("%s %s: %s: %s", method, path, resp.Status, msg)
	}
	return nil
}

func (c *Client) MergeStacked(ctx context.Context, n int, sha string) error {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/pulls/%d/merge-async", n), map[string]string{
		"sha":          sha,
		"merge_method": "merge",
		"merge_action": "direct_merge",
	})
}

func (c *Client) DeleteBranch(ctx context.Context, branch string) error {
	return c.do(ctx, http.MethodDelete, "/git/refs/heads/"+branch, nil)
}
