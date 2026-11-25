package github

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/i-am-tom/ratchet/internal/config"
	"github.com/shurcooL/githubv4"
)

type Client struct {
	gql     *githubv4.Client
	owner   string
	name    string
	Owner   string
	Trusted []string
	Bot     string
}

type auth string

func (t auth) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(t))
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err == nil && resp.StatusCode == http.StatusUnauthorized {
		resp.Body.Close()
		return nil, fmt.Errorf("GITHUB_TOKEN rejected: %s", resp.Status)
	}
	return resp, err
}

func New(ctx context.Context, url string, c *config.Config) (*Client, error) {
	owner, name, _ := strings.Cut(c.Repo, "/")
	cl := &Client{
		gql:     githubv4.NewEnterpriseClient(url, &http.Client{Transport: auth(c.Token)}),
		owner:   owner,
		name:    name,
		Owner:   c.Owner,
		Trusted: c.Trusted,
	}
	var q struct {
		Viewer struct{ Login string }
	}
	if err := cl.gql.Query(ctx, &q, nil); err != nil {
		return nil, fmt.Errorf("resolving bot login: %w", err)
	}
	cl.Bot = q.Viewer.Login
	return cl, nil
}
