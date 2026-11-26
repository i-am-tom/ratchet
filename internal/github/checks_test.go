package github

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/i-am-tom/ratchet/internal/worker"
)

func TestFailures(t *testing.T) {
	var paths []string
	mux := http.NewServeMux()
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"viewer":{"login":"intern-beef"}}}`))
	})
	mux.HandleFunc("/repos/acme/widgets/commits/abc123/check-runs", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		w.Write([]byte(`{"check_runs": [
			{"id": 7, "name": "test", "conclusion": "failure", "details_url": "https://github.com/x", "output": {"summary": ""}, "app": {"slug": "github-actions"}},
			{"id": 8, "name": "build", "conclusion": "success", "details_url": "https://github.com/y", "output": {"summary": ""}, "app": {"slug": "github-actions"}},
			{"id": 9, "name": "external", "conclusion": "failure", "details_url": "https://ci.example/run/1", "output": {"summary": "2 problems"}, "app": {"slug": "other-ci"}}
		]}`))
	})
	mux.HandleFunc("/repos/acme/widgets/actions/jobs/7/logs", func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		for i := 1; i <= 250; i++ {
			fmt.Fprintf(w, "line %d\n", i)
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, err := New(context.Background(), srv.URL+"/graphql", cfg())
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.failures(context.Background(), "abc123")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("failures = %+v, want two", got)
	}
	lines := strings.Split(got[0].Log, "\n")
	if got[0].Name != "test" || len(lines) != 200 || lines[0] != "line 51" || lines[199] != "line 250" {
		t.Errorf("actions failure = %q, %d log lines starting %q", got[0].Name, len(lines), lines[0])
	}
	want := worker.CheckFailure{Name: "external", Summary: "2 problems", URL: "https://ci.example/run/1"}
	if !reflect.DeepEqual(got[1], want) {
		t.Errorf("external failure = %+v, want %+v", got[1], want)
	}
	if len(paths) != 2 {
		t.Errorf("requests = %v, want check-runs and one job log", paths)
	}
}
