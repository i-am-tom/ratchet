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

	"github.com/i-am-tom/ratchet/internal/decide"
)

type Adapter interface {
	Snapshot(ctx context.Context) (decide.Snapshot, error)
	MarkReady(ctx context.Context, pr int) error
	Merge(ctx context.Context, pr int, sha string) error
	MergeStacked(ctx context.Context, pr int, sha string) error
	UpdateBranch(ctx context.Context, pr int, sha string) error
	CloseParent(ctx context.Context, issue int, summary string) error
	DeleteBranch(ctx context.Context, branch string) error
	Retarget(ctx context.Context, pr int, base string) error
	RequestReReview(ctx context.Context, pr int, review int64, from, to string) error
	Comment(ctx context.Context, n int, body string) (int64, error)
	OpenIssue(ctx context.Context, title, body string) error
}

type Spawner interface {
	Running() decide.Running
	Spawn(ctx context.Context, d decide.Decision) error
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
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-events:
		}
	}
}

func DryRun(ctx context.Context, a Adapter, r decide.Running, w io.Writer) error {
	snap, err := a.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	report(w, decide.Decide(snap, r), nil)
	return nil
}

func perform(ctx context.Context, a Adapter, s Spawner, snap decide.Snapshot, ds []decide.Decision, w io.Writer) error {
	results := make([]string, len(ds))
	var errs []error
	for i, d := range ds {
		err := act(ctx, a, s, snap, d)
		switch {
		case d.Action == "skip":
		case errors.Is(err, decide.ErrNativeStack):
			results[i] = "waiting for GitHub to retarget"
		case err != nil:
			results[i] = "error: " + err.Error()
			errs = append(errs, fmt.Errorf("%s %s: %w", d.Kind, d.Name(), err))
		default:
			results[i] = "done"
		}
	}
	report(w, ds, results)
	return errors.Join(errs...)
}

func act(ctx context.Context, a Adapter, s Spawner, snap decide.Snapshot, d decide.Decision) error {
	switch {
	case d.Action == "skip":
		return nil
	case strings.HasPrefix(d.Action, "spawn "):
		return s.Spawn(ctx, d)
	case d.Action == "mark ready":
		return a.MarkReady(ctx, d.Number)
	case d.Action == "merge" || d.Action == "merge stacked":
		p := find(snap, d.Number)
		if p.Draft {
			if err := a.MarkReady(ctx, d.Number); err != nil {
				return err
			}
		}
		if d.Action == "merge" {
			return a.Merge(ctx, d.Number, p.SHA)
		}
		return a.MergeStacked(ctx, d.Number, p.SHA)
	case d.Action == "update branch":
		return a.UpdateBranch(ctx, d.Number, find(snap, d.Number).SHA)
	case d.Action == "request re-review":
		p := find(snap, d.Number)
		v := snap.LatestReview(p)
		return a.RequestReReview(ctx, d.Number, v.ID, v.Commit, p.SHA)
	case d.Action == "close parent":
		return a.CloseParent(ctx, d.Number, d.Detail)
	case d.Action == "delete":
		return a.DeleteBranch(ctx, d.Ref)
	case d.Action == "report failed worker":
		id, err := a.Comment(ctx, d.Number, "The last worker here failed ("+d.Detail+"), so I won't respawn it until something here changes.")
		if err == nil {
			s.Reported(d.Kind, d.Number, id)
		}
		return err
	case d.Action == "retarget":
		return a.Retarget(ctx, d.Number, d.Detail)
	case d.Action == "open issue":
		title := decide.BaseIssueTitle(d.Ref, d.Detail)
		body := fmt.Sprintf("CI is red on `%s`, so every PR based on it fails the same checks. PRs whose only problem is a failure shared with `%s` are skipped until this is fixed.", d.Ref, d.Ref)
		return a.OpenIssue(ctx, title, body)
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
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func report(w io.Writer, ds []decide.Decision, results []string) {
	io.WriteString(w, render(ds, results, Terminal(w)))
}

func render(ds []decide.Decision, results []string, pretty bool) string {
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "KIND\tNUMBER\tSEEN\tDECISION\tRESULT")
	for i, d := range ds {
		seen := "-"
		if d.LastComment != 0 {
			seen = fmt.Sprint(d.LastComment)
		}
		decision := d.Action
		if d.Detail != "" {
			decision += ": " + d.Detail
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", d.Kind, d.Name(), seen, decision, result(results, i))
	}
	tw.Flush()
	if !pretty {
		return buf.String()
	}
	lines := strings.SplitAfter(strings.TrimSuffix(buf.String(), "\n"), "\n")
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

func result(results []string, i int) string {
	if i < len(results) && results[i] != "" {
		return results[i]
	}
	return "-"
}
