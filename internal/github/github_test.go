package github

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i-am-tom/ratchet/internal/config"
)

func serve(t *testing.T, files ...string) (*httptest.Server, *[]string) {
	t.Helper()
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer secret" {
			t.Errorf("Authorization = %q", got)
		}
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, r.Method+" "+r.URL.RequestURI()+" "+string(body))
		if len(files) == 0 {
			t.Errorf("unexpected request")
			http.Error(w, "unexpected request", http.StatusInternalServerError)
			return
		}
		data, err := os.ReadFile(filepath.Join("testdata", files[0]))
		if err != nil {
			t.Error(err)
		}
		files = files[1:]
		w.Write(data)
	}))
	t.Cleanup(func() {
		srv.Close()
		if len(files) != 0 {
			t.Errorf("unserved responses: %v", files)
		}
	})
	return srv, &bodies
}

func cfg() *config.Config {
	return &config.Config{Repo: "acme/widgets", Owner: "owner", Trusted: []string{"owner", "friend"}, Token: "secret", Worker: config.Worker{Command: []string{"/usr/local/bin/claude", "-p"}}}
}

func TestNewResolvesBot(t *testing.T) {
	srv, _ := serve(t, "viewer.json")
	c, err := New(context.Background(), srv.URL, cfg())
	if err != nil {
		t.Fatal(err)
	}
	if c.Bot != "intern-beef" {
		t.Errorf("Bot = %q", c.Bot)
	}
}

func TestNewUnauthorized(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}))
	defer srv.Close()
	_, err := New(context.Background(), srv.URL, cfg())
	if err == nil || !strings.Contains(err.Error(), "GITHUB_TOKEN") {
		t.Errorf("err = %v", err)
	}
}
