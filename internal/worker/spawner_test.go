package worker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/loop"
)

var _ loop.Spawner = (*Spawner)(nil)

func prompt(_ context.Context, d decide.Decision) (Prompted, error) {
	return Prompted{
		Numbers: []int{d.Number},
		Render:  func([]string) (string, error) { return "work on " + d.String(), nil },
	}, nil
}

type poster struct {
	mu        sync.Mutex
	comments  []string
	replies   []string
	edits     []string
	unready   []string
	prs       []string
	prEdits   []string
	closes    []string
	reviews   []string
	issues    []string
	blocks    []string
	reviewErr error
}

func (p *poster) Comment(_ context.Context, n int, body string) (int64, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.comments = append(p.comments, fmt.Sprintf("#%d: %s", n, body))
	return 1, nil
}

func (p *poster) Reply(_ context.Context, thread, body string, resolve bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.replies = append(p.replies, fmt.Sprintf("%s: %s resolve=%t", thread, body, resolve))
	return nil
}

func (p *poster) CreateReview(_ context.Context, n int, event, body string, comments []OutputReviewComment) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.reviewErr != nil {
		return p.reviewErr
	}
	p.reviews = append(p.reviews, fmt.Sprintf("#%d %s: %s %v", n, event, body, comments))
	return nil
}

func (p *poster) reviewed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reviews
}

func (p *poster) EditIssueBody(_ context.Context, n int, body string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.edits = append(p.edits, fmt.Sprintf("#%d: %s", n, body))
	return nil
}

func (p *poster) RemoveReady(_ context.Context, n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unready = append(p.unready, fmt.Sprintf("#%d", n))
	return nil
}

func (p *poster) OpenIssue(_ context.Context, title, body string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.issues = append(p.issues, fmt.Sprintf("%s: %s", title, body))
	return 100 + len(p.issues), nil
}

func (p *poster) followUps() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.issues
}

func (p *poster) CreatePR(_ context.Context, head, base, title, body string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prs = append(p.prs, fmt.Sprintf("%s -> %s: %s: %s", head, base, title, body))
	return nil
}

func (p *poster) opened() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prs
}

func (p *poster) EditPRBody(_ context.Context, n int, body string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prEdits = append(p.prEdits, fmt.Sprintf("#%d: %s", n, body))
	return nil
}

func (p *poster) prBodies() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.prEdits
}

func (p *poster) EnsureBodyCloses(_ context.Context, head string, n int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closes = append(p.closes, fmt.Sprintf("%s closes #%d", head, n))
	return nil
}

func (p *poster) closed() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.closes
}

func (p *poster) AddBlockedBy(_ context.Context, n, blocker int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.blocks = append(p.blocks, fmt.Sprintf("#%d blocked by #%d", n, blocker))
	return nil
}

func (p *poster) AddClosedBy(_ context.Context, n, target int) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.blocks = append(p.blocks, fmt.Sprintf("#%d closed by #%d", n, target))
	return nil
}

func (p *poster) blocked() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.blocks
}

func (p *poster) posted() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.comments, p.replies
}

func (p *poster) applied() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.edits, p.unready
}

func wait(t *testing.T, s *Spawner) {
	t.Helper()
	select {
	case <-s.Exited:
	case <-time.After(10 * time.Second):
		t.Fatal("no exit signal")
	}
}

func TestSpawnRunsCommandInWorktree(t *testing.T) {
	w, head := setup(t)
	t.Setenv("GH_TOKEN", "ambient")
	t.Setenv("GITHUB_TOKEN", "ambient")
	s := New(w, []string{"sh", "-c", "cat; echo; git rev-parse HEAD; pwd; echo \"${GH_TOKEN:-unset}${GITHUB_TOKEN:-unset}\"; exit 1"}, 2, prompt, &poster{})
	s.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	d := decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker", State: "comment 1"}
	if err := s.Spawn(context.Background(), d); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Issues: []int{7}}) {
		t.Errorf("running = %+v", got)
	}
	wait(t, s)
	log := filepath.Join(w.Checkout, ".ratchet", "logs", "issue-7-20260102T030405Z.log")
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	failed := decide.Failed{Kind: "issue", Number: 7, State: "comment 1", Status: "exit status 1", Log: log, Output: string(out)}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Failed: []decide.Failed{failed}}) {
		t.Errorf("running after exit = %+v", got)
	}
	s.Reported("issue", 7, 99)
	failed.Report = 99
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Failed: []decide.Failed{failed}}) {
		t.Errorf("running after report = %+v", got)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) != 5 || lines[0] != "work on issue #7: spawn issue worker" || lines[1] != head || filepath.Base(lines[2]) != "issue-7" || lines[3] != "unsetunset" || lines[4] != "ratchet: exit status 1" {
		t.Fatalf("log:\n%s", out)
	}
	if exists(lines[2]) {
		t.Error("worktree not removed after exit")
	}
}

func TestSpawnCapsParallelism(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, 2, prompt, &poster{})
	ctx := context.Background()
	for _, d := range []decide.Decision{
		{Number: 1, Action: "spawn issue worker"},
		{Number: 2, Action: "spawn stack worker"},
	} {
		if err := s.Spawn(ctx, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Spawn(ctx, decide.Decision{Number: 3, Action: "spawn PR worker"}); !errors.Is(err, ErrFull) {
		t.Errorf("third spawn: %v, want ErrFull", err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Issues: []int{1}, Stacks: []int{2}}) {
		t.Errorf("running = %+v", got)
	}
	if err := s.GC(ctx); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"issue-1", "stack-2"} {
		if !exists(filepath.Join(w.dir(), k)) {
			t.Errorf("GC removed running worktree %s", k)
		}
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for r := s.Running(); len(r.Issues)+len(r.Stacks) > 0; r = s.Running() {
		if time.Now().After(deadline) {
			t.Fatalf("still running: %+v", r)
		}
		wait(t, s)
	}
}

func TestSpawnDiscussionWorkerKeyedByIssue(t *testing.T) {
	w, _ := setup(t)
	release := filepath.Join(t.TempDir(), "release")
	s := New(w, []string{"sh", "-c", `while [ ! -e "$0" ]; do sleep 0.01; done`, release}, 2, Prompt("o/r", fixture{}), &poster{})
	ctx := context.Background()
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn discussion worker"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Issues: []int{9}}) {
		t.Errorf("running = %+v", got)
	}
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn issue worker"}); err == nil {
		t.Error("issue worker spawned while discussion worker running")
	}
	if err := os.WriteFile(release, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if got := s.Running().Failed; len(got) != 1 {
		t.Fatalf("failed = %+v, want one", got)
	}
	if err := s.Spawn(ctx, decide.Decision{Kind: "issue", Number: 9, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, Issues: []int{9}}) {
		t.Errorf("running after respawn = %+v", got)
	}
	wait(t, s)
}

const writeOut = `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"comments":[{"number":7,"body":"hi"}],"replies":[{"thread":"RT_1","body":"done","resolve":true}]}' > .ratchet/out.json`

const zeroMarker = "\n\n<!-- ratchet:seen:0001-01-01T00:00:00Z -->"

func TestSpawnPostsOutput(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", writeOut}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	cs, rs := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: hi" + zeroMarker}) || !reflect.DeepEqual(rs, []string{"RT_1: done" + zeroMarker + " resolve=true"}) {
		t.Errorf("comments = %v, replies = %v", cs, rs)
	}
}

func TestSpawnDiscussionMarksComments(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", writeOut}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: decide.SpawnDiscussion}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	cs, _ := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: hi\n\n" + decide.DiscussionMarker + zeroMarker}) {
		t.Errorf("comments = %v", cs)
	}
}

func TestSpawnRemovesReadyAfterOwnIssueComment(t *testing.T) {
	const replyOnly = `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"replies":[{"thread":"RT_1","body":"done","resolve":false}]}' > .ratchet/out.json`
	for name, tc := range map[string]struct {
		removeReady bool
		script      string
		want        []string
	}{
		"not ready at spawn":          {true, writeOut, []string{"#7"}},
		"ready at spawn":              {false, writeOut, nil},
		"no comment on own issue":     {true, replyOnly, nil},
		"proposal already removed it": {true, `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"sub_issues":[{"title":"One","body":"A"}],"comments":[{"number":7,"body":"hi"}]}' > .ratchet/out.json`, []string{"#7"}},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			p := &poster{}
			s := New(w, []string{"sh", "-c", tc.script}, 2, prompt, p)
			d := decide.Decision{Kind: "issue", Number: 7, Action: decide.SpawnDiscussion, RemoveReady: tc.removeReady}
			if err := s.Spawn(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			if _, unready := p.applied(); !reflect.DeepEqual(unready, tc.want) {
				t.Errorf("unready = %v, want %v", unready, tc.want)
			}
		})
	}
}

const proposed = "Proposed sub-issues:\n\n#### 1. One\n\nA\n\n#### 2. Two\n\nB\n\nAdd the `ready` label to create them as sub-issues and start work; comment to revise.\n\n<!-- ratchet:sub-issues\n[{\"title\":\"One\",\"body\":\"A\"},{\"title\":\"Two\",\"body\":\"B\"}]\n-->"

func TestSpawnProposesSubIssues(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	script := `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"issue_body":"Updated.","sub_issues":[{"title":"One","body":"A"},{"title":"Two","body":"B"}],"comments":[{"number":7,"body":"Decomposed."}]}' > .ratchet/out.json`
	s := New(w, []string{"sh", "-c", script}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	edits, unready := p.applied()
	if !reflect.DeepEqual(edits, []string{"#7: Updated."}) {
		t.Errorf("edits = %v", edits)
	}
	if !reflect.DeepEqual(unready, []string{"#7"}) {
		t.Errorf("unready = %v", unready)
	}
	cs, _ := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: Decomposed.\n\n" + proposed + zeroMarker}) {
		t.Errorf("comments = %v", cs)
	}
}

func TestSpawnProposesSubIssuesWithoutComment(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	script := `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"sub_issues":[{"title":"One","body":"A"},{"title":"Two","body":"B"}]}' > .ratchet/out.json`
	s := New(w, []string{"sh", "-c", script}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	cs, _ := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: " + proposed + zeroMarker}) {
		t.Errorf("comments = %v", cs)
	}
}

func TestSpawnOpensFollowUpIssues(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	script := `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"issues":[{"title":"One","body":"A"},{"title":"Two","body":"B"}],"comments":[{"number":7,"body":"Done."}]}' > .ratchet/out.json`
	s := New(w, []string{"sh", "-c", script}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if is := p.followUps(); !reflect.DeepEqual(is, []string{"One: A", "Two: B"}) {
		t.Errorf("issues = %v", is)
	}
	cs, _ := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: Done." + zeroMarker, "#7: Opened follow-up issues: #101, #102" + zeroMarker}) {
		t.Errorf("comments = %v", cs)
	}
}

func TestSpawnMarksFollowUpComment(t *testing.T) {
	for name, tc := range map[string]struct {
		action decide.Action
		out    string
		want   []string
	}{
		"discussion": {
			decide.SpawnDiscussion,
			`{"issues":[{"title":"One","body":"A"}],"comments":[{"number":7,"body":"Done."}]}`,
			[]string{
				"#7: Done.\n\n" + decide.DiscussionMarker + zeroMarker,
				"#7: Opened follow-up issues: #101\n\n" + decide.DiscussionMarker + zeroMarker,
			},
		},
		"blocked": {
			"spawn issue worker",
			`{"issues":[{"title":"One","body":"A"}],"relationships":[{"type":"blocked-by","number":9}],"comments":[{"number":7,"body":"Blocked."}]}`,
			[]string{
				"#7: Blocked.\n\n" + decide.BlockedMarker + zeroMarker,
				"#7: Opened follow-up issues: #101\n\n" + decide.BlockedMarker + zeroMarker,
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			p := &poster{}
			script := `cat > /dev/null; mkdir -p .ratchet; printf '%s' '` + tc.out + `' > .ratchet/out.json`
			s := New(w, []string{"sh", "-c", script}, 2, prompt, p)
			if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: tc.action}); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			cs, _ := p.posted()
			if !reflect.DeepEqual(cs, tc.want) {
				t.Errorf("comments = %v", cs)
			}
		})
	}
}

func TestSpawnAddsBlockedBy(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	script := `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"relationships":[{"type":"blocked-by","number":9},{"type":"closed-by","number":11}],"comments":[{"number":7,"body":"Blocked."}]}' > .ratchet/out.json`
	s := New(w, []string{"sh", "-c", script}, 2, prompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if got := p.blocked(); !reflect.DeepEqual(got, []string{"#7 blocked by #9", "#7 closed by #11"}) {
		t.Errorf("blocked = %v", got)
	}
	cs, _ := p.posted()
	if !reflect.DeepEqual(cs, []string{"#7: Blocked.\n\n" + decide.BlockedMarker + zeroMarker}) {
		t.Errorf("comments = %v", cs)
	}
}

func TestSpawnPostsSeenMarker(t *testing.T) {
	given := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number, 9},
			Seen:    time.Date(2026, 11, 30, 9, 31, 0, 0, time.UTC),
			Render:  func([]string) (string, error) { return "work", nil },
		}, nil
	}
	marker := "\n\n<!-- ratchet:seen:2026-11-30T09:31:00Z -->"
	for name, tc := range map[string]struct {
		script      string
		want        []string
		wantReplies []string
	}{
		"marker on comment": {writeOut, []string{"#7: hi" + marker}, []string{"RT_1: done" + marker + " resolve=true"}},
		"fallback without out.json": {
			`cat > /dev/null; echo noise; echo 'Did the thing'`,
			[]string{"#7: Did the thing" + marker},
			nil,
		},
		"fallback when target not commented on": {
			`cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"comments":[{"number":9,"body":"hi"}]}' > .ratchet/out.json; echo 'Did the thing'`,
			[]string{"#9: hi" + marker, "#7: Did the thing" + marker},
			nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			p := &poster{}
			s := New(w, []string{"sh", "-c", tc.script}, 2, given, p)
			d := decide.Decision{
				Kind:        "issue",
				Number:      7,
				Action:      "spawn issue worker",
				LastComment: time.Date(2026, 11, 30, 9, 45, 0, 0, time.UTC),
			}
			if err := s.Spawn(context.Background(), d); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			cs, rs := p.posted()
			if !reflect.DeepEqual(cs, tc.want) {
				t.Errorf("comments = %q, want %q", cs, tc.want)
			}
			if !reflect.DeepEqual(rs, tc.wantReplies) {
				t.Errorf("replies = %q, want %q", rs, tc.wantReplies)
			}
		})
	}
}

func TestSpawnFallbackComment(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		want   []string
	}{
		"on failure":    {writeOut + "; exit 1", nil},
		"malformed":     {`cat > /dev/null; mkdir -p .ratchet; echo '{"unknown": []}' > .ratchet/out.json; echo 'Did the thing'`, []string{"#7: Did the thing" + zeroMarker}},
		"number denied": {`cat > /dev/null; mkdir -p .ratchet; echo '{"comments":[{"number":9,"body":"hi"}]}' > .ratchet/out.json; echo 'Did the thing'`, []string{"#7: Did the thing" + zeroMarker}},
		"no file":       {`cat > /dev/null; echo 'Did the thing'`, []string{"#7: Did the thing" + zeroMarker}},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			p := &poster{}
			s := New(w, []string{"sh", "-c", tc.script}, 2, prompt, p)
			if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			cs, rs := p.posted()
			if !reflect.DeepEqual(cs, tc.want) || len(rs) != 0 {
				t.Errorf("comments = %v, replies = %v, want %v", cs, rs, tc.want)
			}
		})
	}
}

func reviewPrompt(_ context.Context, d decide.Decision) (Prompted, error) {
	return Prompted{
		Numbers:     []int{d.Number},
		NeedsReview: true,
		Render:      func([]string) (string, error) { return "review", nil },
	}, nil
}

const writeReview = `cat > /dev/null; mkdir -p .ratchet; printf '%s' '{"review":{"event":"REQUEST_CHANGES","body":"Not yet.","comments":[{"path":"a.go","line":3,"body":"Rename."}]}}' > .ratchet/out.json`

func TestSpawnPostsReview(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", writeReview}, 2, reviewPrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 7, Action: "spawn review worker"}); err != nil {
		t.Fatal(err)
	}
	if got := s.Running(); !reflect.DeepEqual(got, decide.Running{Limit: 2, PRs: []int{7}}) {
		t.Errorf("running = %+v", got)
	}
	wait(t, s)
	want := []string{"#7 REQUEST_CHANGES: Not yet. [{a.go 3  Rename.}]"}
	if got := p.reviewed(); !reflect.DeepEqual(got, want) {
		t.Errorf("reviews = %v, want %v", got, want)
	}
	if got := s.Running().Failed; len(got) != 1 || got[0].Status != "exit status 0" {
		t.Errorf("failed = %+v, want one with status %q", got, "exit status 0")
	}
}

func TestSpawnFailsReviewWorkerWithoutReview(t *testing.T) {
	for name, p := range map[string]*poster{
		"no out.json":  {},
		"review error": {reviewErr: errors.New("422")},
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			script := "cat > /dev/null"
			if p.reviewErr != nil {
				script = writeReview
			}
			s := New(w, []string{"sh", "-c", script}, 2, reviewPrompt, p)
			if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 7, Action: "spawn review worker"}); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			failed := s.Running().Failed
			if len(failed) != 1 || failed[0].Status != "no review posted" {
				t.Errorf("failed = %+v, want one with status %q", failed, "no review posted")
			}
		})
	}
}

func issuePrompt(_ context.Context, d decide.Decision) (Prompted, error) {
	return Prompted{
		Numbers: []int{d.Number},
		Spec:    Spec{Branch: fmt.Sprintf("claude/issue-%d-thing", d.Number)},
		Title:   "Do the thing",
		Render:  func([]string) (string, error) { return "work", nil },
	}, nil
}

func originOf(w Worktrees) string {
	return filepath.Join(filepath.Dir(w.Checkout), "origin.git")
}

func TestShipCommitsPushesAndOpensPR(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null; touch new.go; echo noise; echo 'Add the thing'"}, 2, issuePrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	origin := originOf(w)
	if got := run(t, origin, "git", "log", "-1", "--format=%s", "claude/issue-7-thing"); got != "Add the thing" {
		t.Errorf("subject = %q", got)
	}
	if got := run(t, origin, "git", "log", "-1", "--format=%(trailers:key=Co-Authored-By,valueonly)", "claude/issue-7-thing"); got != "sh <noreply@anthropic.com>" {
		t.Errorf("trailer = %q", got)
	}
	if want := []string{"claude/issue-7-thing -> main: Add the thing: Closes #7"}; !reflect.DeepEqual(p.opened(), want) {
		t.Errorf("prs = %v, want %v", p.opened(), want)
	}
}

func bodyScript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pr-body")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+content+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestShipOpensPRWithScriptBody(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	worker := `cat > /dev/null; touch new.go; mkdir -p .ratchet; printf '{"description":"Adds the thing."}' > .ratchet/out.json; echo 'Add the thing'`
	s := New(w, []string{"sh", "-c", worker}, 2, issuePrompt, p)
	s.PRBody = bodyScript(t, `echo "$RATCHET_PR_DESCRIPTION Changes against $1 in $(basename "$PWD")."`)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"claude/issue-7-thing -> main: Add the thing: Adds the thing. Changes against main in issue-7.\n\nCloses #7"}
	if !reflect.DeepEqual(p.opened(), want) {
		t.Errorf("prs = %v, want %v", p.opened(), want)
	}
}

func TestShipOpensPRWithDescriptionBody(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	worker := `cat > /dev/null; touch new.go; mkdir -p .ratchet; printf '{"description":"Adds the thing."}' > .ratchet/out.json; echo 'Add the thing'`
	s := New(w, []string{"sh", "-c", worker}, 2, issuePrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"claude/issue-7-thing -> main: Add the thing: Adds the thing.\n\nCloses #7"}
	if !reflect.DeepEqual(p.opened(), want) {
		t.Errorf("prs = %v, want %v", p.opened(), want)
	}
}

func TestShipOpensPRWhenBodyScriptFails(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null; touch new.go; echo 'Add the thing'"}, 2, issuePrompt, p)
	s.PRBody = bodyScript(t, "exit 1")
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"claude/issue-7-thing -> main: Add the thing: Closes #7"}
	if !reflect.DeepEqual(p.opened(), want) {
		t.Errorf("prs = %v, want %v", p.opened(), want)
	}
}

func TestShipResumedBranchWithoutNewChanges(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "claude/issue-7-thing", "main~1")
	if err := os.WriteFile(filepath.Join(up, "leftover.go"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, up, "git", "add", ".")
	commit(t, up, "leftover")
	run(t, up, "git", "push", "-q", "origin", "claude/issue-7-thing")

	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null; echo 'Resumed the thing'"}, 2, issuePrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	origin := originOf(w)
	if got := run(t, origin, "git", "log", "-1", "--format=%s", "claude/issue-7-thing"); got != "leftover" {
		t.Errorf("subject = %q, want leftover", got)
	}
	if got := run(t, origin, "git", "rev-parse", "claude/issue-7-thing~1"); got != head {
		t.Errorf("branch~1 = %s, want %s (not rebased onto main)", got, head)
	}
	if want := []string{"claude/issue-7-thing -> main: Resumed the thing: Closes #7"}; !reflect.DeepEqual(p.opened(), want) {
		t.Errorf("prs = %v, want %v", p.opened(), want)
	}
}

func TestShipPushesNothing(t *testing.T) {
	for name, script := range map[string]string{
		"no changes": "cat > /dev/null; echo 'Looked around'",
		"exit 1":     "cat > /dev/null; touch new.go; exit 1",
	} {
		t.Run(name, func(t *testing.T) {
			w, _ := setup(t)
			p := &poster{}
			s := New(w, []string{"sh", "-c", script}, 2, issuePrompt, p)
			if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
				t.Fatal(err)
			}
			wait(t, s)
			cmd := exec.Command("git", "rev-parse", "--verify", "refs/heads/claude/issue-7-thing")
			cmd.Dir = originOf(w)
			if cmd.Run() == nil {
				t.Error("branch pushed")
			}
			if len(p.opened()) != 0 {
				t.Errorf("prs = %v", p.opened())
			}
		})
	}
}

func TestShipPushesRebasedPRBranch(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	if err := os.WriteFile(filepath.Join(up, "feat.txt"), []byte("feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, up, "git", "add", ".")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")

	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number},
			Spec:    Spec{Head: "feat", Base: "main"},
			Title:   "Fix the thing",
			Render:  func([]string) (string, error) { return "work", nil },
		}, nil
	}
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null"}, 2, prPrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	origin := originOf(w)
	if got := run(t, origin, "git", "rev-parse", "feat~1"); got != head {
		t.Errorf("feat~1 = %s, want %s (rebase not pushed)", got, head)
	}
	if len(p.opened()) != 0 {
		t.Errorf("prs = %v", p.opened())
	}
	if len(p.prBodies()) != 0 {
		t.Errorf("pr edits = %v", p.prBodies())
	}
}

func TestShipEditsPRBody(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main")
	run(t, up, "git", "push", "-q", "origin", "feat")

	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number, 7},
			Spec:    Spec{Head: "feat", Base: "main"},
			Title:   "Fix the thing",
			Render:  func([]string) (string, error) { return "work", nil },
		}, nil
	}
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null"}, 2, prPrompt, p)
	s.PRBody = bodyScript(t, `echo "Changes against $1 in $(basename "$PWD")."`)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"#12: Changes against main in pr-12.\n\nCloses #7"}
	if !reflect.DeepEqual(p.prBodies(), want) {
		t.Errorf("pr edits = %v, want %v", p.prBodies(), want)
	}
}

func TestShipEditsPRBodyWithDescription(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main")
	run(t, up, "git", "push", "-q", "origin", "feat")

	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers:  []int{d.Number, 7},
			ClosedBy: []int{9},
			Spec:     Spec{Head: "feat", Base: "main"},
			Title:    "Fix the thing",
			Render:   func([]string) (string, error) { return "work", nil },
		}, nil
	}
	p := &poster{}
	worker := `cat > /dev/null; mkdir -p .ratchet; printf '{"description":"Fixes the thing."}' > .ratchet/out.json`
	s := New(w, []string{"sh", "-c", worker}, 2, prPrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"#12: Fixes the thing.\n\nCloses #7\n\nClosed by #9"}
	if !reflect.DeepEqual(p.prBodies(), want) {
		t.Errorf("pr edits = %v, want %v", p.prBodies(), want)
	}
}

func TestShipFinishesResolvedRebase(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(up, "file.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, up, "git", "add", ".")
	}
	write("main version\n")
	commit(t, up, "main change")
	run(t, up, "git", "push", "-q", "origin", "main")
	head := run(t, up, "git", "rev-parse", "HEAD")
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	write("feat version\n")
	commit(t, up, "feat change")
	run(t, up, "git", "push", "-q", "origin", "feat")

	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number},
			Spec:    Spec{Head: "feat", Base: "main"},
			Title:   "Fix the thing",
			Render:  func([]string) (string, error) { return "work", nil },
		}, nil
	}
	s := New(w, []string{"sh", "-c", "cat > /dev/null; printf 'resolved\\n' > file.txt"}, 2, prPrompt, &poster{})
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	origin := originOf(w)
	if got := run(t, origin, "git", "rev-parse", "feat~1"); got != head {
		t.Errorf("feat~1 = %s, want %s (rebase not finished and pushed)", got, head)
	}
	if got := run(t, origin, "git", "show", "feat:file.txt"); got != "resolved" {
		t.Errorf("file.txt = %q", got)
	}
}

func TestShipCommitFallsBackToTitle(t *testing.T) {
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat > /dev/null; touch new.go"}, 2, issuePrompt, p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if got := run(t, originOf(w), "git", "log", "-1", "--format=%s", "claude/issue-7-thing"); got != "Do the thing" {
		t.Errorf("subject = %q", got)
	}
}

func fakeGH(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	logp := filepath.Join(dir, "gh.log")
	script := "#!/bin/sh\necho \"$@\" >> " + logp + "\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logp
}

func ghCalls(t *testing.T, logp string) []string {
	t.Helper()
	data, err := os.ReadFile(logp)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func stackPrompt(adopt []string) func(context.Context, decide.Decision) (Prompted, error) {
	return func(_ context.Context, d decide.Decision) (Prompted, error) {
		p := Prompted{Numbers: []int{d.Number, 51, 52}, Adopt: adopt}
		for _, l := range []Layer{
			{Number: 51, Title: "First step", Branch: "claude/issue-51-first-step"},
			{Number: 52, Title: "Second step", Branch: "claude/issue-52-second-step"},
		} {
			l.Render = func() (string, error) { return fmt.Sprintf("layer #%d", l.Number), nil }
			p.Layers = append(p.Layers, l)
		}
		return p, nil
	}
}

func TestStackRunsLayersAndSubmits(t *testing.T) {
	ghLog := fakeGH(t)
	w, _ := setup(t)
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat >> prompts.txt; echo 'Implement the layer'"}, 2, stackPrompt(nil), p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 50, Action: "spawn stack worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{
		"stack init claude/issue-51-first-step",
		"stack add claude/issue-52-second-step",
		"stack submit --draft --auto",
	}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
	if want := []string{"claude/issue-51-first-step closes #51", "claude/issue-52-second-step closes #52"}; !reflect.DeepEqual(p.closed(), want) {
		t.Errorf("closes = %v, want %v", p.closed(), want)
	}
	if got := s.Running().Failed[0].Status; got != "exit status 0" {
		t.Errorf("status = %q", got)
	}
}

func TestStackAdoptsExistingBranches(t *testing.T) {
	ghLog := fakeGH(t)
	w, _ := setup(t)
	run(t, w.Checkout, "git", "branch", "claude/issue-49-base", "origin/main")
	run(t, w.Checkout, "git", "branch", "claude/issue-50-next", "origin/main")
	p := &poster{}
	s := New(w, []string{"sh", "-c", "cat >> prompts.txt; echo 'Implement the layer'"}, 2, stackPrompt([]string{"claude/issue-49-base", "claude/issue-50-next"}), p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 50, Action: "spawn stack worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{
		"stack init --adopt claude/issue-49-base claude/issue-50-next",
		"stack add claude/issue-51-first-step",
		"stack add claude/issue-52-second-step",
		"stack submit --draft --auto",
	}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
}

func TestStackStopsAfterFailedLayer(t *testing.T) {
	ghLog := fakeGH(t)
	w, _ := setup(t)
	p := &poster{}
	script := "cat > /dev/null; if [ -e once ]; then exit 1; fi; touch once; echo 'Implement the layer'"
	s := New(w, []string{"sh", "-c", script}, 2, stackPrompt(nil), p)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 50, Action: "spawn stack worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{
		"stack init claude/issue-51-first-step",
		"stack submit --draft --auto",
	}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
	if want := []string{"claude/issue-51-first-step closes #51"}; !reflect.DeepEqual(p.closed(), want) {
		t.Errorf("closes = %v, want %v", p.closed(), want)
	}
	if got := s.Running().Failed[0].Status; !strings.Contains(got, "layer #52") {
		t.Errorf("status = %q", got)
	}
}

func TestUpdateStackRebasesAndPushes(t *testing.T) {
	w, head := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")
	run(t, up, "git", "checkout", "-q", "-b", "feat2", "feat")
	commit(t, up, "feat2")
	run(t, up, "git", "push", "-q", "origin", "feat2")

	dir := t.TempDir()
	ghLog := filepath.Join(dir, "gh.log")
	base := filepath.Join(dir, "base")
	gh := `#!/bin/sh
echo "$@" >> ` + ghLog + `
if [ "$1" = stack ] && [ "$2" = rebase ]; then
	[ -f ` + base + ` ] || git rev-parse feat > ` + base + `
	git merge-base --is-ancestor main feat ||
		git -c user.name=t -c user.email=t@t rebase main feat >/dev/null 2>&1 || exit 1
	git merge-base --is-ancestor feat feat2 ||
		git -c user.name=t -c user.email=t@t rebase --onto feat "$(cat ` + base + `)" feat2 >/dev/null 2>&1 || exit 1
fi
if [ "$1" = stack ] && [ "$2" = push ]; then
	git push --quiet --force origin feat feat2 || exit 1
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	s := New(w, nil, 2, prompt, &poster{})
	if err := s.UpdateStack(context.Background(), 12, "main", []string{"feat", "feat2"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"stack init --adopt feat feat2", "stack rebase", "stack push"}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
	run(t, w.Checkout, "git", "fetch", "-q", "origin", "feat", "feat2")
	if got := run(t, w.Checkout, "git", "rev-parse", "origin/feat~1"); got != head {
		t.Errorf("origin/feat~1 = %s, want %s (stack not rebased onto fresh origin/main)", got, head)
	}
	if exists(filepath.Join(w.Checkout, ".ratchet", "worktrees", "update-12")) {
		t.Error("worktree not removed")
	}
}

func TestUpdateStackFailsWhenRebaseChangesNothing(t *testing.T) {
	ghLog := fakeGH(t)
	w, _ := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")
	s := New(w, nil, 2, prompt, &poster{})
	err := s.UpdateStack(context.Background(), 12, "main", []string{"feat"})
	if err == nil || !strings.Contains(err.Error(), "unchanged") {
		t.Fatalf("err = %v, want unchanged", err)
	}
	want := []string{"stack init --adopt feat", "stack rebase"}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
}

func TestStackedPRWorkerPushesViaGhStack(t *testing.T) {
	ghLog := fakeGH(t)
	w, _ := setup(t)
	up := upstreamOf(w)
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main")
	commit(t, up, "feat")
	run(t, up, "git", "push", "-q", "origin", "feat")
	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number},
			Spec:    Spec{Head: "feat", Base: "main", Stack: []string{"feat"}},
			Title:   "Fix the thing",
			Render:  func([]string) (string, error) { return "work", nil },
		}, nil
	}
	p := &poster{}
	script := `cat > /dev/null; touch new.go; mkdir -p .ratchet; echo '{"description":"New body"}' > .ratchet/out.json; echo 'Fix it'`
	s := New(w, []string{"sh", "-c", script}, 2, prPrompt, p)
	s.PRBody = bodyScript(t, `echo "$RATCHET_PR_DESCRIPTION Changes against $1."`)
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	want := []string{"stack init --adopt feat", "stack rebase", "stack rebase", "stack push"}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
	if want := []string{"#12: New body Changes against main."}; !reflect.DeepEqual(p.prBodies(), want) {
		t.Errorf("pr edits = %v, want %v", p.prBodies(), want)
	}
}

func TestStackedPRWorkerResolvesLayersAbove(t *testing.T) {
	w, _ := setup(t)
	up := upstreamOf(w)
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(up, "file.txt"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		run(t, up, "git", "add", ".")
	}
	write("main version\n")
	commit(t, up, "main change")
	run(t, up, "git", "push", "-q", "origin", "main")
	run(t, up, "git", "checkout", "-q", "-b", "feat", "main~1")
	write("feat version\n")
	commit(t, up, "feat change")
	run(t, up, "git", "push", "-q", "origin", "feat")
	run(t, up, "git", "checkout", "-q", "-b", "feat2", "feat")
	write("feat2 v1\n")
	commit(t, up, "feat2 first")
	write("feat2 v2\n")
	commit(t, up, "feat2 second")
	run(t, up, "git", "push", "-q", "origin", "feat2")
	run(t, w.Checkout, "git", "fetch", "-q", "origin", "feat2:feat2")

	dir := t.TempDir()
	ghLog := filepath.Join(dir, "gh.log")
	base := filepath.Join(dir, "base")
	gh := `#!/bin/sh
echo "$@" >> ` + ghLog + `
if [ "$1" = "stack" ] && [ "$2" = "rebase" ]; then
	[ -f ` + base + ` ] || git rev-parse feat > ` + base + `
	git merge-base --is-ancestor main feat ||
		git -c user.name=t -c user.email=t@t rebase main feat >/dev/null 2>&1 || exit 1
	git merge-base --is-ancestor feat feat2 ||
		git -c user.name=t -c user.email=t@t rebase --onto feat "$(cat ` + base + `)" feat2 >/dev/null 2>&1 || exit 1
fi
if [ "$1" = "stack" ] && [ "$2" = "push" ]; then
	git push --quiet --force origin feat feat2 || exit 1
fi
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	prompts := filepath.Join(dir, "prompts")
	count := filepath.Join(dir, "count")
	script := `cat >> ` + prompts + `; printf '\n----\n' >> ` + prompts + `
n=$(($(cat ` + count + ` 2>/dev/null || echo 0) + 1)); echo $n > ` + count + `
printf "resolved %s\n" $n > file.txt`
	prPrompt := func(_ context.Context, d decide.Decision) (Prompted, error) {
		return Prompted{
			Numbers: []int{d.Number},
			Spec:    Spec{Head: "feat", Base: "main", Stack: []string{"feat", "feat2"}},
			Title:   "Fix the thing",
			Render:  func(cs []string) (string, error) { return "work: " + strings.Join(cs, ","), nil },
			Rebase: func(branch string, cs []string) (string, error) {
				return "rebase " + branch + ": " + strings.Join(cs, ","), nil
			},
		}, nil
	}
	s := New(w, []string{"sh", "-c", script}, 2, prPrompt, &poster{})
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "pr", Number: 12, Action: "spawn PR worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if got := s.Running().Failed[0].Status; got != "exit status 0" {
		t.Fatalf("status = %q", got)
	}
	want := []string{"stack init --adopt feat feat2", "stack rebase", "stack rebase", "stack rebase", "stack push"}
	if got := ghCalls(t, ghLog); !reflect.DeepEqual(got, want) {
		t.Errorf("gh calls = %v, want %v", got, want)
	}
	data, err := os.ReadFile(prompts)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(data); got != "work: file.txt\n----\nrebase feat2: file.txt\n----\nrebase feat2: file.txt\n----\n" {
		t.Errorf("prompts:\n%s", got)
	}
	run(t, w.Checkout, "git", "fetch", "-q", "origin", "feat", "feat2")
	if got, main := run(t, w.Checkout, "git", "rev-parse", "origin/feat~1"), run(t, w.Checkout, "git", "rev-parse", "origin/main"); got != main {
		t.Errorf("origin/feat~1 = %s, want %s (feat not rebased onto main)", got, main)
	}
	if got, feat := run(t, w.Checkout, "git", "rev-parse", "origin/feat2~2"), run(t, w.Checkout, "git", "rev-parse", "origin/feat"); got != feat {
		t.Errorf("origin/feat2~2 = %s, want %s (feat2 not rebased onto new feat)", got, feat)
	}
	if got := run(t, w.Checkout, "git", "show", "origin/feat2:file.txt"); got != "resolved 3" {
		t.Errorf("feat2 file.txt = %q", got)
	}
}

func TestCheck(t *testing.T) {
	for _, tc := range []struct {
		command []string
		ok      bool
	}{
		{[]string{"sh", "-c", "cat >/dev/null; cat check"}, true},
		{[]string{"sh", "-c", "echo permission denied"}, false},
		{[]string{"false"}, false},
	} {
		w, _ := setup(t)
		err := New(w, tc.command, 1, prompt, &poster{}).Check(context.Background())
		if (err == nil) != tc.ok {
			t.Errorf("%q: err = %v", tc.command, err)
		}
		if exists(filepath.Join(w.dir(), "check")) {
			t.Errorf("%q: check worktree not removed", tc.command)
		}
		if exists(filepath.Join(w.Checkout, ".ratchet", "logs")) {
			t.Errorf("%q: check left a log", tc.command)
		}
	}
}

func TestSpawnKeepsEveryRunsLog(t *testing.T) {
	w, _ := setup(t)
	s := New(w, []string{"sh", "-c", `cat; exit "$(ls "$0" | wc -l)"`, filepath.Join(w.Checkout, ".ratchet", "logs")}, 2, prompt, &poster{})
	var stderr bytes.Buffer
	s.Stderr = &stderr
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Now = func() time.Time { return now }
	d := decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}
	for range 2 {
		if err := s.Spawn(context.Background(), d); err != nil {
			t.Fatal(err)
		}
		wait(t, s)
		now = now.Add(time.Minute)
	}
	logs := filepath.Join(w.Checkout, ".ratchet", "logs")
	first, second := filepath.Join(logs, "issue-7-20260102T030405Z.log"), filepath.Join(logs, "issue-7-20260102T030505Z.log")
	for _, p := range []string{first, second} {
		if out, err := os.ReadFile(p); err != nil || !strings.HasPrefix(string(out), "work on issue #7") {
			t.Errorf("%s: %q, %v", p, out, err)
		}
	}
	want := "ratchet: issue-7 exit status 1, log: " + first + "\nratchet: issue-7 exit status 2, log: " + second + "\n"
	if stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
}

func TestSpawnDeletesLogOfSuccessfulRun(t *testing.T) {
	w, _ := setup(t)
	s := New(w, []string{"sh", "-c", "cat"}, 2, prompt, &poster{})
	var stderr bytes.Buffer
	s.Stderr = &stderr
	s.Now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	if err := s.Spawn(context.Background(), decide.Decision{Kind: "issue", Number: 7, Action: "spawn issue worker"}); err != nil {
		t.Fatal(err)
	}
	wait(t, s)
	if p := filepath.Join(w.Checkout, ".ratchet", "logs", "issue-7-20260102T030405Z.log"); exists(p) {
		t.Errorf("log of successful run kept: %s", p)
	}
	if want := "ratchet: issue-7 exit status 0\n"; stderr.String() != want {
		t.Errorf("stderr = %q, want %q", stderr.String(), want)
	}
	failed := s.Running().Failed
	if len(failed) != 1 || failed[0].Log != "" || failed[0].Output != "work on issue #7: spawn issue worker" {
		t.Errorf("failed = %+v, want one with empty log and the session output", failed)
	}
}
