package decide

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

var update = flag.Bool("update", false, "rewrite golden files")

type golden struct {
	Snapshot `yaml:",inline"`
	Running  Running `yaml:"running"`
}

func load(t *testing.T, dir string) golden {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "snapshot.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var c golden
	if err := yaml.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestStackWorkerAdoptsSubIssueBranches(t *testing.T) {
	s := Snapshot{
		Trusted: []string{"owner"},
		Issues: []Issue{
			{Number: 1, Author: "owner", SubIssues: []SubIssue{{Number: 2, State: "open"}, {Number: 3, State: "open"}}},
			{Number: 2, Author: "owner", PRs: []int{10}},
			{Number: 3, Author: "owner", Ready: true},
		},
		PRs: []PR{{Number: 10, Author: "owner", Head: "claude/issue-2-first", Base: "main"}},
	}
	d := Decide(s, Running{})[0]
	if d.Action != SpawnStack || d.Detail != "#3" || !reflect.DeepEqual(d.Layers, []int{3}) || !reflect.DeepEqual(d.Adopt, []string{"claude/issue-2-first"}) {
		t.Errorf("decision = %+v", d)
	}
}

func TestPRWorkerStacked(t *testing.T) {
	solo := Snapshot{Trusted: []string{"owner"}, PRs: []PR{{Number: 10, Author: "owner", Head: "a", Base: "main", CI: "failure"}}}
	if d := Decide(solo, Running{})[0]; d.Action != "spawn PR worker" || d.Stacked {
		t.Errorf("solo decision = %+v", d)
	}
	stacked := Snapshot{Trusted: []string{"owner"}, PRs: []PR{
		{Number: 10, Author: "owner", Head: "a", Base: "main", CI: "failure"},
		{Number: 11, Author: "owner", Head: "b", Base: "a", CI: "failure"},
	}}
	if d := Decide(stacked, Running{})[0]; d.Action != "spawn PR worker" || !d.Stacked || !reflect.DeepEqual(d.Adopt, []string{"a", "b"}) {
		t.Errorf("stacked decision = %+v", d)
	}
}

func TestBehindStackedPRAdoptsWholeStack(t *testing.T) {
	s := Snapshot{Trusted: []string{"owner"}, PRs: []PR{
		{Number: 10, Author: "owner", Head: "a", Base: "main", CI: "success", Mergeable: "yes", Behind: true, Reviews: []Review{{Author: "owner", State: "APPROVED"}}},
		{Number: 11, Author: "owner", Head: "b", Base: "a"},
		{Number: 12, Author: "owner", Head: "c", Base: "b"},
	}}
	d := Decide(s, Running{})[0]
	if d.Action != UpdateStack || !reflect.DeepEqual(d.Adopt, []string{"a", "b", "c"}) {
		t.Errorf("decision = %+v", d)
	}
}

func TestReportFailedCarriesSession(t *testing.T) {
	s := Snapshot{Trusted: []string{"owner"}, Issues: []Issue{{Number: 1, Author: "owner", Ready: true}}}
	for output, want := range map[string]string{
		"":                              "",
		"did things\nwith ``` inside\n": "<details>\n<summary>Worker session</summary>\n\n````\ndid things\nwith ``` inside\n````\n\n</details>",
	} {
		r := Running{Failed: []Failed{{Kind: "issue", Number: 1, State: "comment 0, PRs [], sub-issues 0", Status: "exit status 0", Output: output}}}
		d := Decide(s, r)[0]
		if d.Action != ReportFailed || d.Detail != "exit status 0" || d.Body != want {
			t.Errorf("output %q: decision = %+v, want body %q", output, d, want)
		}
	}
}

func TestParseClosedBy(t *testing.T) {
	for body, want := range map[string][]int{
		"Closed by #4": {4},
		"Body text.\n\nClosed by #4\r\nclosed by #5": {4, 5},
		"Closed by #4\nClosed by #4":                 {4},
		"Mentioned closed by #4 inline":              nil,
		"Closed by #4 trailing words":                nil,
		"":                                           nil,
	} {
		if got := ParseClosedBy(body); !reflect.DeepEqual(got, want) {
			t.Errorf("ParseClosedBy(%q) = %v, want %v", body, got, want)
		}
	}
	if got := ClosedByTrailer(9); got != "Closed by #9" {
		t.Errorf("trailer = %q", got)
	}
}

func TestGolden(t *testing.T) {
	snaps, err := filepath.Glob("testdata/*/snapshot.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, snap := range snaps {
		dir := filepath.Dir(snap)
		t.Run(filepath.Base(dir), func(t *testing.T) {
			c := load(t, dir)
			var b strings.Builder
			for _, d := range Decide(c.Snapshot, c.Running) {
				b.WriteString(d.String() + "\n")
			}
			got := b.String()
			path := filepath.Join(dir, "want.txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("got:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}
