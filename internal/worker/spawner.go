package worker

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/i-am-tom/ratchet/internal/decide"
)

var ErrFull = errors.New("max_parallel workers running")

type Poster interface {
	Comment(ctx context.Context, n int, body string) (int64, error)
	Reply(ctx context.Context, thread, body string, resolve bool) error
	CreateReview(ctx context.Context, n int, event, body string, comments []OutputReviewComment) error
	EditIssueBody(ctx context.Context, n int, body string) error
	RemoveReady(ctx context.Context, n int) error
	OpenIssue(ctx context.Context, title, body string) (int, error)
	CreatePR(ctx context.Context, head, base, title, body string) error
	EditPRBody(ctx context.Context, n int, body string) error
	EnsureBodyCloses(ctx context.Context, head string, n int) error
	AddBlockedBy(ctx context.Context, n, blocker int) error
	AddClosedBy(ctx context.Context, n, target int) error
}

type Spawner struct {
	Exited chan struct{}
	Now    func() time.Time
	Stderr io.Writer
	PRBody string

	worktrees   Worktrees
	command     []string
	maxParallel int
	prompt      func(context.Context, decide.Decision) (Prompted, error)
	poster      Poster
	mu          sync.Mutex
	running     map[string]decide.Decision
	failed      map[string]decide.Failed
}

func New(w Worktrees, command []string, maxParallel int, prompt func(context.Context, decide.Decision) (Prompted, error), poster Poster) *Spawner {
	return &Spawner{
		Exited:      make(chan struct{}, 1),
		Now:         time.Now,
		Stderr:      os.Stderr,
		worktrees:   w,
		command:     command,
		maxParallel: maxParallel,
		prompt:      prompt,
		poster:      poster,
		running:     map[string]decide.Decision{},
		failed:      map[string]decide.Failed{},
	}
}

func key(d decide.Decision) (string, error) {
	switch d.Action {
	case decide.SpawnIssue, decide.SpawnDiscussion:
		return fmt.Sprintf("issue-%d", d.Number), nil
	case decide.SpawnStack:
		return fmt.Sprintf("stack-%d", d.Number), nil
	case decide.SpawnPR, decide.SpawnReview:
		return fmt.Sprintf("pr-%d", d.Number), nil
	}
	return "", fmt.Errorf("not a spawn decision: %q", d.Action)
}

func (s *Spawner) Running() decide.Running {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := decide.Running{Limit: s.maxParallel}
	for _, d := range s.running {
		switch d.Action {
		case decide.SpawnIssue, decide.SpawnDiscussion:
			r.Issues = append(r.Issues, d.Number)
		case decide.SpawnStack:
			r.Stacks = append(r.Stacks, d.Number)
		case decide.SpawnPR, decide.SpawnReview:
			r.PRs = append(r.PRs, d.Number)
		}
	}
	slices.Sort(r.Issues)
	slices.Sort(r.Stacks)
	slices.Sort(r.PRs)
	for _, f := range s.failed {
		r.Failed = append(r.Failed, f)
	}
	slices.SortFunc(r.Failed, func(a, b decide.Failed) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.Number, b.Number))
	})
	return r
}

func (s *Spawner) Spawn(ctx context.Context, d decide.Decision) error {
	k, err := key(d)
	if err != nil {
		return err
	}
	prompt, err := s.prompt(ctx, d)
	if err != nil {
		return err
	}
	s.mu.Lock()
	switch _, busy := s.running[k]; {
	case busy:
		s.mu.Unlock()
		return fmt.Errorf("%s: already running", k)
	case len(s.running) >= s.maxParallel:
		s.mu.Unlock()
		return ErrFull
	}
	s.running[k] = d
	delete(s.failed, failedKey(d.Kind, d.Number))
	s.mu.Unlock()

	if err := s.start(ctx, k, d, prompt); err != nil {
		err = errors.Join(err, s.worktrees.Remove(ctx, k))
		s.finish(k, nil)
		return err
	}
	return nil
}

func (s *Spawner) start(ctx context.Context, k string, d decide.Decision, prompt Prompted) error {
	if len(prompt.Layers) > 0 {
		return s.startStack(ctx, k, d, prompt)
	}
	dir, conflicts, err := s.worktrees.Create(ctx, k, prompt.Spec)
	if err != nil {
		return err
	}
	text, err := prompt.Render(conflicts)
	if err != nil {
		return err
	}
	log, path, err := s.logFile(k)
	if err != nil {
		return err
	}
	cmd := s.cmd(context.Background(), dir, text)
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		log.Close()
		return err
	}
	go func() {
		f := decide.Failed{Kind: d.Kind, Number: d.Number, State: d.State, Log: path}
		werr := cmd.Wait()
		if werr != nil {
			fmt.Fprintf(log, "ratchet: %v\n", werr)
			f.Status = werr.Error()
		} else {
			if serr := s.ship(context.Background(), dir, path, d.Number, prompt, log); serr != nil {
				fmt.Fprintf(log, "ratchet: %v\n", serr)
				werr = serr
			} else if reviewed := s.post(dir, d.Number, prompt.Numbers, d.Action == decide.SpawnDiscussion, d.RemoveReady, prompt.Seen, subject(path, prompt.Title), log); prompt.NeedsReview && !reviewed {
				werr = errors.New("no review posted")
				fmt.Fprintf(log, "ratchet: %v\n", werr)
			}
		}
		if cmd.ProcessState != nil {
			f.Status = cmd.ProcessState.String()
		}
		if werr != nil {
			f.Status = werr.Error()
		}
		s.conclude(k, path, fmt.Sprint(cmd.ProcessState), werr == nil, f, log)
	}()
	return nil
}

func (s *Spawner) UpdateStack(ctx context.Context, n int, base string, stack []string) error {
	k := fmt.Sprintf("update-%d", n)
	dir, conflicts, err := s.worktrees.Create(ctx, k, Spec{Head: stack[0], Base: base, Stack: stack})
	var heads []string
	switch {
	case err != nil:
	case len(conflicts) > 0:
		err = fmt.Errorf("rebase conflicts in %s", strings.Join(conflicts, ", "))
	default:
		switch heads, err = gitLines(ctx, dir, "rev-parse", stack[0], "origin/"+stack[0]); {
		case err != nil:
		case heads[0] == heads[1]:
			err = fmt.Errorf("nothing to push: %s unchanged by rebase onto %s", stack[0], base)
		default:
			err = s.worktrees.gh(ctx, dir, "stack", "push")
		}
	}
	return errors.Join(err, s.worktrees.Remove(ctx, k))
}

func (s *Spawner) startStack(ctx context.Context, k string, d decide.Decision, p Prompted) error {
	dir, _, err := s.worktrees.Create(ctx, k, Spec{})
	if err != nil {
		return err
	}
	log, path, err := s.logFile(k)
	if err != nil {
		return err
	}
	go func() {
		f := decide.Failed{Kind: d.Kind, Number: d.Number, State: d.State, Log: path, Status: "exit status 0"}
		werr := s.stack(context.Background(), dir, path, p, log)
		if werr != nil {
			fmt.Fprintf(log, "ratchet: %v\n", werr)
			f.Status = werr.Error()
		}
		s.conclude(k, path, f.Status, werr == nil, f, log)
	}()
	return nil
}

func (s *Spawner) stack(ctx context.Context, dir, logPath string, p Prompted, log *os.File) error {
	if len(p.Adopt) > 0 {
		if err := s.worktrees.gh(ctx, dir, append([]string{"stack", "init", "--adopt"}, p.Adopt...)...); err != nil {
			return err
		}
		if err := git(ctx, dir, "checkout", p.Adopt[len(p.Adopt)-1]); err != nil {
			return err
		}
	} else if err := s.worktrees.gh(ctx, dir, "stack", "init", p.Layers[0].Branch); err != nil {
		return err
	}
	done, err := s.layers(ctx, dir, logPath, p, log)
	if done == 0 {
		return err
	}
	if serr := s.worktrees.gh(ctx, dir, "stack", "submit", "--draft", "--auto"); serr != nil {
		return errors.Join(err, serr)
	}
	for _, l := range p.Layers[:done] {
		if cerr := s.poster.EnsureBodyCloses(ctx, l.Branch, l.Number); cerr != nil {
			fmt.Fprintf(log, "ratchet: %v\n", cerr)
		}
	}
	return err
}

func (s *Spawner) layers(ctx context.Context, dir, logPath string, p Prompted, log *os.File) (int, error) {
	for i, l := range p.Layers {
		text, err := l.Render()
		if err != nil {
			return i, err
		}
		cmd := s.cmd(ctx, dir, text)
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Run(); err != nil {
			return i, fmt.Errorf("layer #%d: %w", l.Number, err)
		}
		dirty, err := gitLines(ctx, dir, "status", "--porcelain")
		if err != nil {
			return i, err
		}
		if len(dirty) == 0 {
			return i, fmt.Errorf("layer #%d: no changes", l.Number)
		}
		if i > 0 || len(p.Adopt) > 0 {
			if err := s.worktrees.gh(ctx, dir, "stack", "add", l.Branch); err != nil {
				return i, err
			}
		}
		if _, err := s.commit(ctx, dir, logPath, l.Title); err != nil {
			return i, err
		}
		s.post(dir, l.Number, p.Numbers, false, false, p.Seen, subject(logPath, l.Title), log)
		os.Remove(filepath.Join(dir, ".ratchet", "out.json"))
	}
	return len(p.Layers), nil
}

func (s *Spawner) logFile(k string) (*os.File, string, error) {
	logs := filepath.Join(s.worktrees.Checkout, ".ratchet", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return nil, "", err
	}
	path := filepath.Join(logs, k+"-"+s.Now().UTC().Format("20060102T150405Z")+".log")
	log, err := os.Create(path)
	return log, path, err
}

func (s *Spawner) conclude(k, path, status string, ok bool, f decide.Failed, log *os.File) {
	rerr := s.worktrees.Remove(context.Background(), k)
	if rerr != nil {
		fmt.Fprintf(log, "ratchet: %v\n", rerr)
	}
	log.Close()
	f.Output = tail(path)
	if ok && rerr == nil && os.Remove(path) == nil {
		fmt.Fprintf(s.Stderr, "ratchet: %s %s\n", k, status)
		f.Log = ""
	} else {
		fmt.Fprintf(s.Stderr, "ratchet: %s %s, log: %s\n", k, status, path)
	}
	s.finish(k, &f)
}

const outputLimit = 50_000

func tail(path string) string {
	data, err := os.ReadFile(path)
	if err != nil || len(data) <= outputLimit {
		return string(data)
	}
	return "(truncated)\n" + string(data[len(data)-outputLimit:])
}

func (s *Spawner) post(dir string, n int, given []int, discussion, removeReady bool, seen time.Time, summary string, log io.Writer) bool {
	var o Output
	data, err := os.ReadFile(filepath.Join(dir, ".ratchet", "out.json"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		fmt.Fprintf(log, "ratchet: %v\n", err)
	default:
		if o, err = ParseOutput(data, given); err != nil {
			fmt.Fprintf(log, "ratchet: out.json: %v\n", err)
			o = Output{}
		}
	}
	marker := "\n\n" + decide.SeenMarker(seen)
	ctx := context.Background()
	reviewed := false
	if o.Review != nil {
		if err := s.poster.CreateReview(ctx, n, o.Review.Event, o.Review.Body, o.Review.Comments); err != nil {
			fmt.Fprintf(log, "ratchet: review on #%d: %v\n", n, err)
		} else {
			reviewed = true
		}
	}
	if o.IssueBody != "" {
		if err := s.poster.EditIssueBody(ctx, n, o.IssueBody); err != nil {
			fmt.Fprintf(log, "ratchet: edit #%d body: %v\n", n, err)
		}
	}
	proposal := ""
	unreadied := false
	if len(o.SubIssues) > 0 {
		subs := make([]decide.Proposed, len(o.SubIssues))
		for k, sub := range o.SubIssues {
			subs[k] = decide.Proposed{Title: sub.Title, Body: sub.Body}
		}
		marker, err := decide.MarshalProposal(subs)
		if err != nil {
			fmt.Fprintf(log, "ratchet: proposal: %v\n", err)
		} else {
			proposal = proposalBody(subs, marker)
			unreadied = true
			if err := s.poster.RemoveReady(ctx, n); err != nil {
				fmt.Fprintf(log, "ratchet: remove ready from #%d: %v\n", n, err)
			}
		}
	}
	blocked := slices.ContainsFunc(o.Relationships, func(r OutputRelationship) bool {
		return r.Type == "blocked-by"
	})
	answered := false
	for _, c := range o.Comments {
		body := c.Body
		if proposal != "" && c.Number == n {
			body += "\n\n" + proposal
			proposal = ""
		}
		if discussion {
			body += "\n\n" + decide.DiscussionMarker
		}
		if blocked && c.Number == n {
			body += "\n\n" + decide.BlockedMarker
		}
		if _, err := s.poster.Comment(ctx, c.Number, body+marker); err != nil {
			fmt.Fprintf(log, "ratchet: comment on #%d: %v\n", c.Number, err)
		} else if c.Number == n {
			answered = true
		}
	}
	if proposal != "" {
		if _, err := s.poster.Comment(ctx, n, proposal+marker); err != nil {
			fmt.Fprintf(log, "ratchet: comment on #%d: %v\n", n, err)
		} else {
			answered = true
		}
	}
	if removeReady && answered && !unreadied {
		if err := s.poster.RemoveReady(ctx, n); err != nil {
			fmt.Fprintf(log, "ratchet: remove ready from #%d: %v\n", n, err)
		}
	}
	for _, r := range o.Replies {
		if err := s.poster.Reply(ctx, r.Thread, r.Body+marker, r.Resolve); err != nil {
			fmt.Fprintf(log, "ratchet: reply to %s: %v\n", r.Thread, err)
		}
	}
	for _, rel := range o.Relationships {
		var err error
		switch rel.Type {
		case "closed-by":
			err = s.poster.AddClosedBy(ctx, n, rel.Number)
		default:
			err = s.poster.AddBlockedBy(ctx, n, rel.Number)
		}
		if err != nil {
			fmt.Fprintf(log, "ratchet: %s #%d on #%d: %v\n", rel.Type, rel.Number, n, err)
		}
	}
	var followUps []string
	for _, i := range o.Issues {
		num, err := s.poster.OpenIssue(ctx, i.Title, i.Body)
		if err != nil {
			fmt.Fprintf(log, "ratchet: open issue %q: %v\n", i.Title, err)
			continue
		}
		followUps = append(followUps, fmt.Sprintf("#%d", num))
	}
	if len(followUps) > 0 {
		body := "Opened follow-up issues: " + strings.Join(followUps, ", ")
		if discussion {
			body += "\n\n" + decide.DiscussionMarker
		}
		if blocked {
			body += "\n\n" + decide.BlockedMarker
		}
		if _, err := s.poster.Comment(ctx, n, body+marker); err != nil {
			fmt.Fprintf(log, "ratchet: comment on #%d: %v\n", n, err)
		}
	}
	if marker != "" && !answered {
		body := summary
		if discussion {
			body += "\n\n" + decide.DiscussionMarker
		}
		if blocked {
			body += "\n\n" + decide.BlockedMarker
		}
		if _, err := s.poster.Comment(ctx, n, body+marker); err != nil {
			fmt.Fprintf(log, "ratchet: comment on #%d: %v\n", n, err)
		}
	}
	return reviewed
}

func proposalBody(subs []decide.Proposed, marker string) string {
	var b strings.Builder
	b.WriteString("Proposed sub-issues:")
	for k, sub := range subs {
		fmt.Fprintf(&b, "\n\n#### %d. %s", k+1, sub.Title)
		if sub.Body != "" {
			b.WriteString("\n\n" + sub.Body)
		}
	}
	b.WriteString("\n\nAdd the `ready` label to create them as sub-issues and start work; comment to revise.\n\n" + marker)
	return b.String()
}

func (s *Spawner) ship(ctx context.Context, dir, logPath string, n int, p Prompted, log *os.File) error {
	if p.Spec.Branch == "" && p.Spec.Head == "" {
		return nil
	}
	if err := s.finishRebase(ctx, dir, p, log); err != nil {
		return err
	}
	committed, err := s.commit(ctx, dir, logPath, p.Title)
	if err != nil {
		return err
	}
	if p.Spec.Head != "" {
		if len(p.Spec.Stack) > 0 {
			if err := s.rebaseStack(ctx, dir, p, log); err != nil {
				return err
			}
			if err := s.worktrees.gh(ctx, dir, "stack", "push"); err != nil {
				return err
			}
		} else if err := git(ctx, dir, "push", "--force-with-lease", "origin", p.Spec.Head); err != nil {
			return err
		}
		if body := s.prBody(ctx, dir, p.Spec.Base, log); body != "" {
			for _, m := range p.Numbers[1:] {
				body += fmt.Sprintf("\n\nCloses #%d", m)
			}
			if s.PRBody == "" {
				for _, m := range p.ClosedBy {
					body += "\n\n" + decide.ClosedByTrailer(m)
				}
			}
			if err := s.poster.EditPRBody(ctx, n, body); err != nil {
				fmt.Fprintf(log, "ratchet: edit #%d body: %v\n", n, err)
			}
		}
		return nil
	}
	if !committed && !s.resumed(ctx, dir) {
		return nil
	}
	if err := git(ctx, dir, "push", "--force-with-lease", "-u", "origin", p.Spec.Branch); err != nil {
		return err
	}
	title := subject(logPath, p.Title)
	body := fmt.Sprintf("Closes #%d", n)
	if b := s.prBody(ctx, dir, s.worktrees.Branch, log); b != "" {
		body = b + "\n\n" + body
	}
	return s.poster.CreatePR(ctx, p.Spec.Branch, s.worktrees.Branch, title, body)
}

func (s *Spawner) prBody(ctx context.Context, dir, base string, log io.Writer) string {
	if s.PRBody == "" {
		return strings.TrimSpace(description(dir))
	}
	cmd := exec.CommandContext(ctx, s.PRBody, base)
	cmd.Dir = dir
	cmd.Stderr = log
	cmd.Env = append(os.Environ(), "RATCHET_PR_DESCRIPTION="+description(dir))
	out, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(log, "ratchet: pr_body %s: %v\n", s.PRBody, err)
		return ""
	}
	return strings.TrimSpace(string(out))
}

func description(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".ratchet", "out.json"))
	if err != nil {
		return ""
	}
	var o struct {
		Description string `json:"description"`
	}
	json.Unmarshal(data, &o)
	return o.Description
}

func (s *Spawner) resumed(ctx context.Context, dir string) bool {
	lines, err := gitLines(ctx, dir, "rev-list", "-1", "HEAD", "--not", "origin/"+s.worktrees.Branch)
	return err == nil && len(lines) > 0
}

func (s *Spawner) commit(ctx context.Context, dir, logPath, title string) (bool, error) {
	dirty, err := gitLines(ctx, dir, "status", "--porcelain")
	if err != nil || len(dirty) == 0 {
		return false, err
	}
	if err := git(ctx, dir, "add", "-A"); err != nil {
		return false, err
	}
	msg := subject(logPath, title) + "\n\nCo-Authored-By: " + filepath.Base(s.command[0]) + " <noreply@anthropic.com>"
	return true, git(ctx, dir, "-c", "user.name=ratchet", "-c", "user.email=ratchet@localhost", "commit", "-m", msg)
}

func (s *Spawner) rebaseStack(ctx context.Context, dir string, p Prompted, log *os.File) error {
	for {
		err := s.worktrees.gh(ctx, dir, "stack", "rebase")
		if err == nil {
			return nil
		}
		conflicts, cerr := gitLines(ctx, dir, "diff", "--name-only", "--diff-filter=U")
		if cerr != nil || len(conflicts) == 0 {
			return errors.Join(err, cerr)
		}
		if err := s.resolve(ctx, dir, p, log, conflicts); err != nil {
			return err
		}
		if err := s.finishRebase(ctx, dir, p, log); err != nil {
			return err
		}
	}
}

func (s *Spawner) resolve(ctx context.Context, dir string, p Prompted, log *os.File, conflicts []string) error {
	if p.Rebase == nil {
		return fmt.Errorf("conflicts in %s with no rebase prompt", strings.Join(conflicts, ", "))
	}
	text, err := p.Rebase(rebaseHead(ctx, dir), conflicts)
	if err != nil {
		return err
	}
	cmd := s.cmd(ctx, dir, text)
	cmd.Stdout, cmd.Stderr = log, log
	return cmd.Run()
}

func rebaseHead(ctx context.Context, dir string) string {
	paths, err := gitLines(ctx, dir, "rev-parse", "--git-path", "rebase-merge")
	if err != nil || len(paths) == 0 {
		return ""
	}
	path := paths[0]
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	data, err := os.ReadFile(filepath.Join(path, "head-name"))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(data)), "refs/heads/")
}

func (s *Spawner) finishRebase(ctx context.Context, dir string, p Prompted, log *os.File) error {
	for rebasing(ctx, dir) {
		if err := git(ctx, dir, "add", "-A"); err != nil {
			return err
		}
		err := git(ctx, dir, "-c", "user.name=ratchet", "-c", "user.email=ratchet@localhost", "-c", "core.editor=true", "rebase", "--continue")
		if err == nil {
			continue
		}
		conflicts, cerr := gitLines(ctx, dir, "diff", "--name-only", "--diff-filter=U")
		if cerr != nil || len(conflicts) == 0 || p.Rebase == nil {
			return errors.Join(err, cerr)
		}
		if err := s.resolve(ctx, dir, p, log, conflicts); err != nil {
			return err
		}
	}
	return nil
}

func rebasing(ctx context.Context, dir string) bool {
	paths, err := gitLines(ctx, dir, "rev-parse", "--git-path", "rebase-merge")
	if err != nil || len(paths) == 0 {
		return false
	}
	path := paths[0]
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	_, err = os.Stat(path)
	return err == nil
}

func subject(logPath, fallback string) string {
	data, err := os.ReadFile(logPath)
	if err != nil {
		return fallback
	}
	lines := strings.Split(string(data), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return fallback
}

func (s *Spawner) cmd(ctx context.Context, dir, prompt string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, s.command[0], s.command[1:]...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = slices.DeleteFunc(os.Environ(), func(e string) bool {
		return strings.HasPrefix(e, "GH_TOKEN=") || strings.HasPrefix(e, "GITHUB_TOKEN=")
	})
	return cmd
}

func (s *Spawner) Check(ctx context.Context) (err error) {
	const k = "check"
	dir, _, err := s.worktrees.Create(ctx, k, Spec{})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.worktrees.Remove(context.Background(), k)) }()
	nonce := rand.Text()
	if err := os.WriteFile(filepath.Join(dir, k), []byte(nonce), 0o644); err != nil {
		return err
	}
	out, err := s.cmd(ctx, dir, "Read the file `"+k+"` in the current directory and reply with its contents verbatim.").CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte(nonce)) {
		return fmt.Errorf("worker.command %q could not read a file in its worktree (exit: %v): %s", s.command, err, out)
	}
	return nil
}

func (s *Spawner) finish(k string, f *decide.Failed) {
	s.mu.Lock()
	delete(s.running, k)
	if f != nil {
		s.failed[failedKey(f.Kind, f.Number)] = *f
	}
	s.mu.Unlock()
	select {
	case s.Exited <- struct{}{}:
	default:
	}
}

func (s *Spawner) Reported(kind string, n int, comment int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.failed[failedKey(kind, n)]; ok {
		f.Report = comment
		s.failed[failedKey(kind, n)] = f
	}
}

func failedKey(kind string, n int) string {
	return fmt.Sprintf("%s-%d", kind, n)
}

func (s *Spawner) GC(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.running))
	for k := range s.running {
		keys = append(keys, k)
	}
	return s.worktrees.GC(ctx, keys)
}
