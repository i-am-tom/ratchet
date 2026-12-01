package loop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/i-am-tom/ratchet/internal/decide"
	"golang.org/x/term"
)

type Adapter interface {
	Snapshot(ctx context.Context) (decide.Snapshot, error)
	MarkReady(ctx context.Context, pr int) error
	Merge(ctx context.Context, pr int, sha string) error
	MergeStacked(ctx context.Context, pr int, sha string) error
	UpdateBranch(ctx context.Context, pr int, sha string) error
	CloseParent(ctx context.Context, issue int, summary string) error
	CloseRedundant(ctx context.Context, n int, target string) error
	DeleteBranch(ctx context.Context, branch string) error
	Retarget(ctx context.Context, pr int, base string) error
	RequestReReview(ctx context.Context, pr int, review int64, from, to string) error
	Comment(ctx context.Context, n int, body string) (int64, error)
	OpenIssue(ctx context.Context, title, body string) (int, error)
	CreateSubIssue(ctx context.Context, parent int, title, body string) (int, error)
}

type Spawner interface {
	Running() decide.Running
	Spawn(ctx context.Context, d decide.Decision) error
	UpdateStack(ctx context.Context, n int, base string, stack []string) error
	Reported(kind string, n int, comment int64)
}

func Iterate(ctx context.Context, a Adapter, s Spawner, w io.Writer) (bool, error) {
	snap, err := a.Snapshot(ctx)
	if err != nil {
		return false, fmt.Errorf("snapshot: %w", err)
	}
	r := s.Running()
	ds := decide.Decide(snap, r)
	return decide.Idle(snap, r, ds), perform(ctx, a, s, snap, ds, w)
}

func Run(ctx context.Context, iterate func(context.Context) (bool, error), events <-chan struct{}, untilIdle bool, stderr io.Writer) {
	for {
		idle, err := iterate(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "ratchet:", err)
		} else if idle && untilIdle {
			fmt.Fprintln(stderr, "ratchet: idle; exiting (--until-idle)")
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-events:
		}
	}
}

func perform(ctx context.Context, a Adapter, s Spawner, snap decide.Snapshot, ds []decide.Decision, w io.Writer) error {
	results := make([]string, len(ds))
	var errs []error
	for i, d := range ds {
		err := act(ctx, a, s, snap, d)
		switch {
		case d.Action == decide.Skip:
		case errors.Is(err, decide.ErrNativeStack):
			results[i] = "waiting for GitHub to retarget"
		case err != nil:
			results[i] = "error: " + err.Error()
			errs = append(errs, fmt.Errorf("%s %s: %w", d.Kind, d.Name(), err))
		default:
			results[i] = "done"
		}
	}
	report(w, snap, ds, results)
	return errors.Join(errs...)
}

func act(ctx context.Context, a Adapter, s Spawner, snap decide.Snapshot, d decide.Decision) error {
	switch d.Action {
	case decide.Skip:
		return nil
	case decide.SpawnIssue, decide.SpawnDiscussion, decide.SpawnStack, decide.SpawnPR, decide.SpawnReview:
		return s.Spawn(ctx, d)
	case decide.MarkReady:
		return a.MarkReady(ctx, d.Number)
	case decide.Merge, decide.MergeStacked:
		p := find(snap, d.Number)
		if p.Draft {
			if err := a.MarkReady(ctx, d.Number); err != nil {
				return err
			}
		}
		if d.Action == decide.Merge {
			return a.Merge(ctx, d.Number, p.SHA)
		}
		return a.MergeStacked(ctx, d.Number, p.SHA)
	case decide.UpdateBranch:
		return a.UpdateBranch(ctx, d.Number, find(snap, d.Number).SHA)
	case decide.UpdateStack:
		return s.UpdateStack(ctx, d.Number, find(snap, d.Number).Base, d.Adopt)
	case decide.RequestReReview:
		p := find(snap, d.Number)
		v := snap.LatestReview(p)
		return a.RequestReReview(ctx, d.Number, v.ID, v.Commit, p.SHA)
	case decide.CloseParent:
		return a.CloseParent(ctx, d.Number, d.Detail)
	case decide.CloseRedundant:
		return a.CloseRedundant(ctx, d.Number, d.Detail)
	case decide.CreateSubIssues:
		var created []string
		var errs []error
		for _, sub := range d.SubIssues {
			n, err := a.CreateSubIssue(ctx, d.Number, sub.Title, sub.Body)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			created = append(created, fmt.Sprintf("#%d", n))
		}
		if len(created) > 0 {
			_, err := a.Comment(ctx, d.Number, "Created sub-issues: "+strings.Join(created, ", ")+"\n\n"+decide.CreatedMarker)
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	case decide.Delete:
		return a.DeleteBranch(ctx, d.Ref)
	case decide.ReportFailed:
		body := "The last worker here failed (" + d.Detail + "), so I won't respawn it until something here changes."
		if d.Body != "" {
			body += "\n\n" + d.Body
		}
		id, err := a.Comment(ctx, d.Number, body)
		if err == nil {
			s.Reported(d.Kind, d.Number, id)
		}
		return err
	case decide.Retarget:
		return a.Retarget(ctx, d.Number, d.Detail)
	case decide.OpenIssue:
		if d.Kind == "task" {
			_, err := a.OpenIssue(ctx, d.Ref, d.Body)
			return err
		}
		title := decide.BaseIssueTitle(d.Ref, d.Detail)
		body := fmt.Sprintf("CI is red on `%s`, so every PR based on it fails the same checks. PRs whose only problem is a failure shared with `%s` are skipped until this is fixed.", d.Ref, d.Ref)
		_, err := a.OpenIssue(ctx, title, body)
		return err
	}
	return fmt.Errorf("unknown action %q", d.Action)
}

func find(snap decide.Snapshot, n int) decide.PR {
	for _, p := range snap.PRs {
		if p.Number == n {
			return p
		}
	}
	return decide.PR{}
}

const (
	bold  = "\x1b[1m"
	red   = "\x1b[31m"
	green = "\x1b[32m"
	reset = "\x1b[0m"
)

func Terminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

func report(w io.Writer, snap decide.Snapshot, ds []decide.Decision, results []string) {
	io.WriteString(w, render(snap, ds, results, Terminal(w), width(w)))
}

func width(w io.Writer) int {
	f, ok := w.(*os.File)
	if !ok {
		return 0
	}
	cols, _, err := term.GetSize(int(f.Fd()))
	if err != nil {
		return 0
	}
	return cols
}

func title(s decide.Snapshot, d decide.Decision) string {
	switch d.Kind {
	case "issue":
		for _, i := range s.Issues {
			if i.Number == d.Number {
				return i.Title
			}
		}
	case "pr":
		for _, p := range s.PRs {
			if p.Number == d.Number {
				return p.Title
			}
		}
	}
	return "-"
}

func render(snap decide.Snapshot, ds []decide.Decision, results []string, pretty bool, cols int) string {
	titles, longest := make([]string, len(ds)), 0
	for i, d := range ds {
		titles[i] = title(snap, d)
		longest = max(longest, utf8.RuneCountInString(titles[i]))
	}
	table := tabulate(ds, titles, results)
	if over := widest(table) - cols; cols > 0 && over > 0 {
		budget := max(longest-over, 6)
		for i, t := range titles {
			if r := []rune(t); len(r) > budget {
				titles[i] = string(r[:budget-1]) + "…"
			}
		}
		table = tabulate(ds, titles, results)
	}
	if !pretty {
		return table
	}
	lines := strings.SplitAfter(strings.TrimSuffix(table, "\n"), "\n")
	var out strings.Builder
	out.WriteString(bold + strings.TrimSuffix(lines[0], "\n") + reset + "\n")
	for i, line := range lines[1:] {
		line = strings.TrimSuffix(line, "\n")
		r := result(results, i)
		switch {
		case r == "done":
			line = strings.TrimSuffix(line, r) + green + r + reset
		case strings.HasPrefix(r, "error: "):
			line = strings.TrimSuffix(line, r) + red + r + reset
		}
		out.WriteString(line + "\n")
	}
	return out.String()
}

func tabulate(ds []decide.Decision, titles, results []string) string {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "KIND\tNUMBER\tTITLE\tSEEN\tDECISION\tRESULT")
	for i, d := range ds {
		seen := "-"
		if !d.LastComment.IsZero() {
			seen = d.LastComment.UTC().Format("2006-01-02 15:04")
		}
		decision := string(d.Action)
		if d.Detail != "" {
			decision += ": " + d.Detail
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", d.Kind, d.Name(), titles[i], seen, decision, result(results, i))
	}
	tw.Flush()
	return buf.String()
}

func widest(table string) int {
	n := 0
	for line := range strings.Lines(table) {
		n = max(n, utf8.RuneCountInString(strings.TrimSuffix(line, "\n")))
	}
	return n
}

func result(results []string, i int) string {
	if i < len(results) && results[i] != "" {
		return results[i]
	}
	return "-"
}
