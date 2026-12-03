package worker

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
)

var update = flag.Bool("update", false, "rewrite golden prompts")

type fixture struct{}

func (fixture) IssueContext(_ context.Context, n int, last time.Time) (IssueContext, error) {
	ic := IssueContext{
		Number: n,
		Title:  fmt.Sprintf("Fixture issue %d", n),
		Author: "owner",
		Body:   "Do the thing.",
	}
	all := []Comment{
		{ID: 1000, Author: "owner", Body: "Please.", At: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)},
		{ID: 1001, Author: "rando", Body: "Me too!", At: time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC), Untrusted: true},
		{ID: 1002, Author: "owner", Body: "Go ahead.", At: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)},
	}
	for _, c := range all {
		if !c.At.After(last) {
			ic.Comments = append(ic.Comments, c)
		}
	}
	if n == 50 {
		ic.SubIssues = []IssueContext{{
			Number:   51,
			Title:    "First step",
			Author:   "intern-beef",
			Body:     "Part of #50",
			Comments: []Comment{{ID: 1003, Author: "friend", Body: "A note.", At: time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)}},
		}}
	}
	return ic, nil
}

func (fixture) PRContext(_ context.Context, n int, last time.Time) (PRContext, error) {
	return PRContext{
		Number: n,
		Title:  fmt.Sprintf("Fixture PR %d", n),
		Author: "intern-beef",
		Body:   "Closes #7\n\nClosed by #9",
		Base:   "main",
		Head:   "claude/issue-7-thing",
		Diff:   "diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n+added",
		Comments: []Comment{
			{ID: 1004, Author: "owner", Body: "Fix this.", At: time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)},
		},
		Review: ReviewContext{Author: "intern-beef", Body: "Verdict: REQUEST_CHANGES\n\nSplit this function."},
		Threads: []ThreadContext{{
			ID:       "RT_kwDOabc123",
			Path:     "a.go",
			Line:     3,
			Comments: []Comment{{ID: 2000, Author: "rando", Body: "Rename it.", At: time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC), Untrusted: true}},
		}},
		Closes: []IssueContext{{
			Number:   7,
			Title:    "Fixture issue 7",
			Author:   "owner",
			Body:     "Do the thing.",
			Comments: []Comment{{ID: 1000, Author: "owner", Body: "Please.", At: time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)}},
		}},
		Failures: []CheckFailure{
			{Name: "test", Log: "--- FAIL: TestThing\nFAIL"},
			{Name: "external-lint", Summary: "2 problems", URL: "https://ci.example/run/1"},
		},
	}, nil
}

func TestPromptGolden(t *testing.T) {
	issueSeen := time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC)
	discussionSeen := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	stackSeen := time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC)
	prSeen := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	for name, d := range map[string]decide.Decision{
		"issue":                {Kind: "issue", Number: 7, Action: "spawn issue worker", LastComment: issueSeen},
		"issue-conflicts":      {Kind: "issue", Number: 7, Action: "spawn issue worker", LastComment: issueSeen},
		"issue-new":            {Kind: "issue", Number: 8, Action: "spawn issue worker"},
		"discussion":           {Kind: "issue", Number: 9, Action: "spawn discussion worker", LastComment: discussionSeen},
		"stack":                {Kind: "issue", Number: 50, Action: "spawn stack worker", Layers: []int{51, 52}, LastComment: stackSeen},
		"pr":                   {Kind: "pr", Number: 12, Action: "spawn PR worker", Detail: "CI failed, conflicts, new comment", LastComment: prSeen},
		"pr-conflicts":         {Kind: "pr", Number: 12, Action: "spawn PR worker", Detail: "conflicts", LastComment: prSeen},
		"pr-conflicts-stacked": {Kind: "pr", Number: 12, Action: "spawn PR worker", Detail: "conflicts", LastComment: prSeen, Stacked: true, Covers: []int{13, 14}},
		"rebase":               {Kind: "pr", Number: 12, Action: "spawn PR worker", Detail: "conflicts", LastComment: prSeen, Stacked: true, Covers: []int{13, 14}},
		"review":               {Kind: "pr", Number: 12, Action: "spawn review worker", LastComment: prSeen},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := Prompt("o/r", fixture{})(context.Background(), d)
			if err != nil {
				t.Fatal(err)
			}
			var conflicts []string
			if strings.Contains(name, "-conflicts") || name == "rebase" {
				conflicts = []string{"a.go", "b.go"}
			}
			render := p.Render
			if d.Action == "spawn stack worker" {
				render = func([]string) (string, error) { return p.Layers[0].Render() }
			}
			if name == "rebase" {
				render = func(cs []string) (string, error) { return p.Rebase("claude/issue-13-next", cs) }
			}
			got, err := render(conflicts)
			if err != nil {
				t.Fatal(err)
			}
			for _, cmd := range []string{"git add", "git commit", "git push", "git rebase", "git checkout", "git fetch", "git worktree", "gh stack", "gh pr", "gh issue"} {
				if strings.Contains(got, cmd) {
					t.Errorf("prompt tells the worker to run %q", cmd)
				}
			}
			path := filepath.Join("testdata", "prompt-"+name+".txt")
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

func TestPromptSpec(t *testing.T) {
	f := Prompt("o/r", fixture{})
	p, err := f(context.Background(), decide.Decision{Number: 7, Action: "spawn issue worker"})
	if err != nil || !reflect.DeepEqual(p.Spec, Spec{Branch: "claude/issue-7-fixture-issue-7"}) {
		t.Errorf("issue spec = %+v (%v)", p.Spec, err)
	}
	p, err = f(context.Background(), decide.Decision{Number: 12, Action: "spawn PR worker"})
	if err != nil || !reflect.DeepEqual(p.Spec, Spec{Head: "claude/issue-7-thing", Base: "main"}) {
		t.Errorf("pr spec = %+v (%v)", p.Spec, err)
	}
	p, err = f(context.Background(), decide.Decision{Number: 9, Action: "spawn discussion worker"})
	if err != nil || !reflect.DeepEqual(p.Spec, Spec{}) {
		t.Errorf("discussion spec = %+v (%v)", p.Spec, err)
	}
	p, err = f(context.Background(), decide.Decision{Number: 12, Action: "spawn review worker"})
	if err != nil || !reflect.DeepEqual(p.Spec, Spec{Detach: "claude/issue-7-thing"}) || !p.NeedsReview {
		t.Errorf("review spec = %+v needsReview=%t (%v)", p.Spec, p.NeedsReview, err)
	}
}

func TestSlug(t *testing.T) {
	for title, want := range map[string]string{
		"Put issue context in worker prompts": "put-issue-context-in-worker-prompts",
		"Fix the  (very) bad bug!":            "fix-the-very-bad-bug",
		"ALL CAPS":                            "all-caps",
		"":                                    "issue",
		"A really long title that goes on and on and on and on": "a-really-long-title-that-goes-on-and-on",
	} {
		if got := slug(title); got != want {
			t.Errorf("slug(%q) = %q, want %q", title, got, want)
		}
	}
}

func TestPromptLayers(t *testing.T) {
	d := decide.Decision{Number: 50, Action: "spawn stack worker", Layers: []int{51, 52}, Adopt: []string{"claude/issue-49-base"}}
	p, err := Prompt("o/r", fixture{})(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p.Adopt, []string{"claude/issue-49-base"}) {
		t.Errorf("adopt = %v", p.Adopt)
	}
	var got []string
	for _, l := range p.Layers {
		got = append(got, fmt.Sprintf("#%d %s", l.Number, l.Branch))
	}
	want := []string{"#51 claude/issue-51-first-step", "#52 claude/issue-52-issue"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("layers = %v, want %v", got, want)
	}
}

func TestPromptNumbers(t *testing.T) {
	f := Prompt("o/r", fixture{})
	p, err := f(context.Background(), decide.Decision{Number: 50, Action: "spawn stack worker"})
	if err != nil || !reflect.DeepEqual(p.Numbers, []int{50, 51}) {
		t.Errorf("stack numbers = %v (%v), want [50 51]", p.Numbers, err)
	}
	p, err = f(context.Background(), decide.Decision{Number: 12, Action: "spawn PR worker"})
	if err != nil || !reflect.DeepEqual(p.Numbers, []int{12, 7}) {
		t.Errorf("pr numbers = %v (%v), want [12 7]", p.Numbers, err)
	}
	if !reflect.DeepEqual(p.ClosedBy, []int{9}) {
		t.Errorf("pr closed-by = %v, want [9]", p.ClosedBy)
	}
}

func TestPromptSeenClampedToFetchedComments(t *testing.T) {
	f := Prompt("o/r", fixture{})
	missed := time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		d    decide.Decision
		want time.Time
	}{
		"issue trigger present": {
			decide.Decision{Number: 7, Action: "spawn issue worker", LastComment: time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC)},
			time.Date(2026, 11, 1, 11, 0, 0, 0, time.UTC),
		},
		"issue trigger missing": {
			decide.Decision{Number: 7, Action: "spawn issue worker", LastComment: missed},
			time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
		},
		"issue context empty": {
			decide.Decision{Number: 7, Action: "spawn issue worker", LastComment: time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)},
			time.Time{},
		},
		"stack counts sub-issue comments": {
			decide.Decision{Number: 50, Action: "spawn stack worker", Layers: []int{51}, LastComment: missed},
			time.Date(2026, 11, 1, 13, 0, 0, 0, time.UTC),
		},
		"pr counts thread comments": {
			decide.Decision{Number: 12, Action: "spawn PR worker", LastComment: missed},
			time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC),
		},
		"review counts thread comments": {
			decide.Decision{Number: 12, Action: "spawn review worker", LastComment: missed},
			time.Date(2026, 11, 2, 11, 0, 0, 0, time.UTC),
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, err := f(context.Background(), tc.d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.Seen.Equal(tc.want) {
				t.Errorf("seen = %v, want %v", p.Seen, tc.want)
			}
		})
	}
}

func TestPromptRejectsNonSpawn(t *testing.T) {
	if _, err := Prompt("o/r", fixture{})(context.Background(), decide.Decision{Action: "merge"}); err == nil {
		t.Error("want error")
	}
}
