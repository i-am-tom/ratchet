package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/i-am-tom/ratchet/internal/worker"
)

const logLines = 200

func (c *Client) failures(ctx context.Context, sha string) ([]worker.CheckFailure, error) {
	b, err := c.send(ctx, http.MethodGet, "/commits/"+sha+"/check-runs", "application/vnd.github+json", nil)
	if err != nil {
		return nil, err
	}
	var r struct {
		CheckRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
			DetailsURL string `json:"details_url"`
			Output     struct {
				Summary string `json:"summary"`
			} `json:"output"`
			App struct {
				Slug string `json:"slug"`
			} `json:"app"`
		} `json:"check_runs"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	var fs []worker.CheckFailure
	for _, cr := range r.CheckRuns {
		if cr.Conclusion != "failure" {
			continue
		}
		f := worker.CheckFailure{Name: cr.Name}
		if cr.App.Slug == "github-actions" {
			log, err := c.send(ctx, http.MethodGet, fmt.Sprintf("/actions/jobs/%d/logs", cr.ID), "application/vnd.github+json", nil)
			if err != nil {
				return nil, err
			}
			f.Log = tail(string(log), logLines)
		} else {
			f.Summary = cr.Output.Summary
			f.URL = cr.DetailsURL
		}
		fs = append(fs, f)
	}
	return fs, nil
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
