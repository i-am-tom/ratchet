package loop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/i-am-tom/ratchet/internal/decide"
)

type fake struct {
	snap    decide.Snapshot
	snapErr error
	running decide.Running
	fail    map[string]error
	calls   []string
	created int
}

func (f *fake) record(call string) error {
	f.calls = append(f.calls, call)
	return f.fail[call]
}

func (f *fake) Snapshot(context.Context) (decide.Snapshot, error) { return f.snap, f.snapErr }

func (f *fake) MarkReady(_ context.Context, pr int) error {
	return f.record(fmt.Sprintf("mark ready #%d", pr))
}

func (f *fake) Merge(_ context.Context, pr int, sha string) error {
	return f.record(fmt.Sprintf("merge #%d %s", pr, sha))
}

func (f *fake) MergeStacked(_ context.Context, pr int, sha string) error {
	return f.record(fmt.Sprintf("merge stacked #%d %s", pr, sha))
}

func (f *fake) UpdateBranch(_ context.Context, pr int, sha string) error {
	return f.record(fmt.Sprintf("update branch #%d %s", pr, sha))
}

func (f *fake) CloseParent(_ context.Context, issue int, summary string) error {
	return f.record(fmt.Sprintf("close parent #%d %s", issue, summary))
}

func (f *fake) CloseRedundant(_ context.Context, n int, target string) error {
	return f.record(fmt.Sprintf("close redundant #%d %s", n, target))
}

func (f *fake) DeleteBranch(_ context.Context, branch string) error {
	return f.record("delete branch " + branch)
}

func (f *fake) Retarget(_ context.Context, pr int, base string) error {
	return f.record(fmt.Sprintf("retarget #%d %s", pr, base))
}

func (f *fake) RequestReReview(_ context.Context, pr int, review int64, from, to string) error {
	return f.record(fmt.Sprintf("request re-review #%d %d %s..%s", pr, review, from, to))
}

func (f *fake) Comment(_ context.Context, n int, body string) (int64, error) {
	return 42, f.record(fmt.Sprintf("comment #%d %s", n, body))
}

func (f *fake) OpenIssue(_ context.Context, title, body string) (int, error) {
	return 42, f.record("open issue " + title + ": " + body)
}

func (f *fake) CreateSubIssue(_ context.Context, parent int, title, body string) (int, error) {
	f.created++
	return 50 + f.created, f.record(fmt.Sprintf("create sub-issue #%d %s: %s", parent, title, body))
}

func (f *fake) Running() decide.Running { return f.running }

func (f *fake) Reported(kind string, n int, comment int64) {
	f.record(fmt.Sprintf("reported %s #%d %d", kind, n, comment))
}

func (f *fake) Spawn(_ context.Context, d decide.Decision) error {
	return f.record(fmt.Sprintf("%s #%d", d.Action, d.Number))
}

func (f *fake) UpdateStack(_ context.Context, n int, base string, stack []string) error {
	return f.record(fmt.Sprintf("update stack #%d %s %s", n, base, strings.Join(stack, " ")))
}

var snap = decide.Snapshot{Trusted: []string{"owner"}, PRs: []decide.PR{
	{Number: 7, SHA: "aaa", Title: "Add widgets"},
	{Number: 8, SHA: "bbb", Title: "Fix gadgets"},
	{Number: 14, SHA: "eee", Draft: true, Title: "Draft one"},
	{Number: 15, SHA: "fff", Draft: true, Title: "Draft two"},
	{Number: 12, SHA: "ddd", Title: "Re-review me", Reviews: []decide.Review{{ID: 99, Commit: "ccc", Author: "owner", State: "APPROVED", DiffChanged: true}}},
}}

var decisions = []decide.Decision{
	{Kind: "issue", Number: 1, Action: "spawn issue worker", LastComment: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)},
	{Kind: "issue", Number: 2, Action: "spawn stack worker", Detail: "#3, #4"},
	{Kind: "issue", Number: 5, Action: "close parent", Detail: "#3, #4"},
	{Kind: "issue", Number: 6, Action: "skip", Detail: "awaiting sign-off", LastComment: time.Date(2026, 1, 2, 6, 6, 0, 0, time.UTC)},
	{Kind: "pr", Number: 7, Action: "merge"},
	{Kind: "pr", Number: 8, Action: "merge stacked"},
	{Kind: "pr", Number: 9, Action: "mark ready"},
	{Kind: "pr", Number: 10, Action: "spawn PR worker", Detail: "CI failed"},
	{Kind: "branch", Ref: "claude/a", Action: "delete"},
	{Kind: "pr", Number: 12, Action: "request re-review"},
	{Kind: "pr", Number: 13, Action: "retarget", Detail: "main"},
	{Kind: "pr", Number: 14, Action: "merge"},
	{Kind: "pr", Number: 15, Action: "merge stacked"},
	{Kind: "pr", Number: 16, Action: "report failed worker", Detail: "exit status 1", Body: "<details>\n<summary>Worker session</summary>\n\n```\nsession text\n```\n\n</details>"},
	{Kind: "branch", Ref: "main", Action: "open issue", Detail: "test"},
	{Kind: "pr", Number: 7, Action: "update branch"},
	{Kind: "issue", Number: 17, Action: "create sub-issues", Detail: "One, Two", SubIssues: []decide.Proposed{{Title: "One", Body: "A"}, {Title: "Two", Body: "B"}}},
}

func TestPerformActsOnEveryDecision(t *testing.T) {
	f := &fake{}
	var out bytes.Buffer
	if err := perform(context.Background(), f, f, snap, decisions, &out); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"spawn issue worker #1",
		"spawn stack worker #2",
		"close parent #5 #3, #4",
		"merge #7 aaa",
		"merge stacked #8 bbb",
		"mark ready #9",
		"spawn PR worker #10",
		"delete branch claude/a",
		"request re-review #12 99 ccc..ddd",
		"retarget #13 main",
		"mark ready #14",
		"merge #14 eee",
		"mark ready #15",
		"merge stacked #15 fff",
		"comment #16 The last worker here failed (exit status 1), so I won't respawn it until something here changes.\n\n<details>\n<summary>Worker session</summary>\n\n```\nsession text\n```\n\n</details>",
		"reported pr #16 42",
		"open issue CI is failing on main: test: CI is red on `main`, so every PR based on it fails the same checks. PRs whose only problem is a failure shared with `main` are skipped until this is fixed.",
		"update branch #7 aaa",
		"create sub-issue #17 One: A",
		"create sub-issue #17 Two: B",
		"comment #17 Created sub-issues: #51, #52\n\n<!-- ratchet:sub-issues-created -->",
	}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
	table := `KIND    NUMBER    TITLE         SEEN              DECISION                             RESULT
issue   #1        -             2026-01-01 11:00  spawn issue worker                   done
issue   #2        -             -                 spawn stack worker: #3, #4           done
issue   #5        -             -                 close parent: #3, #4                 done
issue   #6        -             2026-01-02 06:06  skip: awaiting sign-off              -
pr      #7        Add widgets   -                 merge                                done
pr      #8        Fix gadgets   -                 merge stacked                        done
pr      #9        -             -                 mark ready                           done
pr      #10       -             -                 spawn PR worker: CI failed           done
branch  claude/a  -             -                 delete                               done
pr      #12       Re-review me  -                 request re-review                    done
pr      #13       -             -                 retarget: main                       done
pr      #14       Draft one     -                 merge                                done
pr      #15       Draft two     -                 merge stacked                        done
pr      #16       -             -                 report failed worker: exit status 1  done
branch  main      -             -                 open issue: test                     done
pr      #7        Add widgets   -                 update branch                        done
issue   #17       -             -                 create sub-issues: One, Two          done
`
	if out.String() != table {
		t.Errorf("table:\n%s\nwant:\n%s", out.String(), table)
	}
}

func TestPerformUpdatesStack(t *testing.T) {
	f := &fake{}
	ds := []decide.Decision{{Kind: "pr", Number: 7, Action: "update stack", Adopt: []string{"a", "b"}}}
	s := decide.Snapshot{PRs: []decide.PR{{Number: 7, Base: "main", Head: "a"}}}
	var out bytes.Buffer
	if err := perform(context.Background(), f, f, s, ds, &out); err != nil {
		t.Fatal(err)
	}
	if want := []string{"update stack #7 main a b"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
}

func TestPerformClosesRedundant(t *testing.T) {
	f := &fake{}
	ds := []decide.Decision{{Kind: "pr", Number: 40, Action: "close redundant", Detail: "#38"}}
	var out bytes.Buffer
	if err := perform(context.Background(), f, f, snap, ds, &out); err != nil {
		t.Fatal(err)
	}
	if want := []string{"close redundant #40 #38"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
}

func TestPerformOpensTaskIssues(t *testing.T) {
	f := &fake{}
	ds := []decide.Decision{{Kind: "task", Ref: "Audit the docs (2026-11)", Action: "open issue", Body: "Check everything."}}
	var out bytes.Buffer
	if err := perform(context.Background(), f, f, snap, ds, &out); err != nil {
		t.Fatal(err)
	}
	want := []string{"open issue Audit the docs (2026-11): Check everything."}
	if !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
}

func TestPerformNativeStackRetargetIsNotAnError(t *testing.T) {
	f := &fake{fail: map[string]error{"retarget #13 main": decide.ErrNativeStack}}
	ds := []decide.Decision{{Kind: "pr", Number: 13, Action: "retarget", Detail: "main"}}
	var out bytes.Buffer
	if err := perform(context.Background(), f, f, snap, ds, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "waiting for GitHub to retarget") {
		t.Errorf("table:\n%s", out.String())
	}
}

func TestPerformReportsFailuresAndCarriesOn(t *testing.T) {
	boom := errors.New("boom")
	f := &fake{fail: map[string]error{"merge #7 aaa": boom}}
	ds := []decide.Decision{
		{Kind: "pr", Number: 7, Action: "merge"},
		{Kind: "pr", Number: 9, Action: "mark ready"},
		{Kind: "pr", Number: 12, Action: "rebase"},
	}
	var out bytes.Buffer
	err := perform(context.Background(), f, f, snap, ds, &out)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
	if !strings.Contains(err.Error(), `unknown action "rebase"`) {
		t.Errorf("err = %v, want unknown action", err)
	}
	if want := []string{"merge #7 aaa", "mark ready #9"}; !slices.Equal(f.calls, want) {
		t.Errorf("calls = %q, want %q", f.calls, want)
	}
	table := `KIND  NUMBER  TITLE         SEEN  DECISION    RESULT
pr    #7      Add widgets   -     merge       error: boom
pr    #9      -             -     mark ready  done
pr    #12     Re-review me  -     rebase      error: unknown action "rebase"
`
	if out.String() != table {
		t.Errorf("table:\n%s\nwant:\n%s", out.String(), table)
	}
}

func TestRenderPrettyColorsHeaderAndResults(t *testing.T) {
	ds := []decide.Decision{
		{Kind: "pr", Number: 7, Action: "merge"},
		{Kind: "pr", Number: 8, Action: "merge"},
		{Kind: "issue", Number: 6, Action: "skip"},
	}
	results := []string{"done", "error: boom", ""}
	got := render(decide.Snapshot{}, ds, results, true, 0)
	for _, want := range []string{
		bold + "KIND",
		green + "done" + reset,
		red + "error: boom" + reset,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("render missing %q:\n%q", want, got)
		}
	}
	plain := strings.NewReplacer(bold, "", green, "", red, "", reset, "").Replace(got)
	if plain != render(decide.Snapshot{}, ds, results, false, 0) {
		t.Errorf("stripped pretty output differs from plain:\n%q\n%q", plain, render(decide.Snapshot{}, ds, results, false, 0))
	}
}

func TestRenderTruncatesTitlesToFit(t *testing.T) {
	s := decide.Snapshot{PRs: []decide.PR{{Number: 7, Title: strings.Repeat("x", 50)}}}
	ds := []decide.Decision{{Kind: "pr", Number: 7, Action: "merge"}}
	got := render(s, ds, nil, false, 60)
	for line := range strings.Lines(got) {
		if n := utf8.RuneCountInString(strings.TrimSuffix(line, "\n")); n > 60 {
			t.Errorf("line is %d columns, want at most 60: %q", n, line)
		}
	}
	if !strings.Contains(got, "x…") {
		t.Errorf("want an ellipsis-truncated title:\n%s", got)
	}
	if narrow := render(s, ds, nil, false, 10); !strings.Contains(narrow, strings.Repeat("x", 5)+"…") || strings.Contains(narrow, strings.Repeat("x", 6)) {
		t.Errorf("want a minimum of 5 title characters plus an ellipsis:\n%s", narrow)
	}
	if wide := render(s, ds, nil, false, 0); !strings.Contains(wide, strings.Repeat("x", 50)) {
		t.Errorf("want the full title without a width:\n%s", wide)
	}
}

func TestTerminal(t *testing.T) {
	if Terminal(&bytes.Buffer{}) {
		t.Error("buffer is not a terminal")
	}
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if Terminal(f) {
		t.Error("/dev/null is not a terminal")
	}
}

func TestIterateDecidesFromSnapshot(t *testing.T) {
	f := &fake{snap: decide.Snapshot{
		Issues: []decide.Issue{{Number: 1}},
		PRs:    []decide.PR{{Number: 2}},
	}}
	var out bytes.Buffer
	idle, err := Iterate(context.Background(), f, f, &out)
	if err != nil {
		t.Fatal(err)
	}
	if !idle {
		t.Error("idle = false, want true")
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %q, want none", f.calls)
	}
	for _, row := range []string{"issue  #1", "pr     #2"} {
		if !strings.Contains(out.String(), row) {
			t.Errorf("table missing %q:\n%s", row, out.String())
		}
	}
}

func TestIterateStopsOnSnapshotError(t *testing.T) {
	boom := errors.New("boom")
	f := &fake{snapErr: boom}
	var out bytes.Buffer
	if _, err := Iterate(context.Background(), f, f, &out); !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
	if out.Len() != 0 || len(f.calls) != 0 {
		t.Errorf("out = %q, calls = %q, want nothing", out.String(), f.calls)
	}
}

type script struct {
	idle   []bool
	errs   []error
	events chan struct{}
	burst  int
	calls  chan int
	n      int
}

func (s *script) iterate(context.Context) (bool, error) {
	i := s.n
	s.n++
	for range s.burst {
		select {
		case s.events <- struct{}{}:
		default:
		}
	}
	s.burst = 0
	s.calls <- s.n
	var err error
	if i < len(s.errs) {
		err = s.errs[i]
	}
	return i < len(s.idle) && s.idle[i], err
}

func start(s *script, untilIdle bool, stderr io.Writer) (context.CancelFunc, chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		Run(ctx, s.iterate, s.events, untilIdle, stderr)
		close(done)
	}()
	return cancel, done
}

func TestRunIteratesOnStartupAndPerEvent(t *testing.T) {
	s := &script{events: make(chan struct{}, 1), calls: make(chan int)}
	cancel, done := start(s, false, io.Discard)
	<-s.calls
	s.events <- struct{}{}
	<-s.calls
	s.burst = 3
	s.events <- struct{}{}
	<-s.calls
	<-s.calls
	cancel()
	<-done
	if s.n != 4 {
		t.Errorf("iterations = %d, want 4", s.n)
	}
}

func TestRunUntilIdle(t *testing.T) {
	boom := errors.New("boom")
	s := &script{
		idle:   []bool{false, true, true},
		errs:   []error{nil, boom, nil},
		events: make(chan struct{}, 1),
		calls:  make(chan int),
	}
	var stderr bytes.Buffer
	cancel, done := start(s, true, &stderr)
	defer cancel()
	<-s.calls
	s.events <- struct{}{}
	<-s.calls
	s.events <- struct{}{}
	<-s.calls
	<-done
	if s.n != 3 {
		t.Errorf("iterations = %d, want 3", s.n)
	}
	if want := "ratchet: idle; exiting (--until-idle)\n"; !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr = %q, want suffix %q", stderr.String(), want)
	}
}

func TestRunWithoutUntilIdleKeepsGoing(t *testing.T) {
	s := &script{idle: []bool{true, true, true}, events: make(chan struct{}, 1), calls: make(chan int)}
	cancel, done := start(s, false, io.Discard)
	for range 2 {
		<-s.calls
		s.events <- struct{}{}
	}
	<-s.calls
	cancel()
	<-done
}
