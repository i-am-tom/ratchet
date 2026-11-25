package loop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/i-am-tom/ratchet/internal/decide"
)

type Adapter interface {
	Snapshot(ctx context.Context) (decide.Snapshot, error)
	MarkReady(ctx context.Context, pr int) error
	Merge(ctx context.Context, pr int, sha string) error
	MergeStacked(ctx context.Context, pr int, sha string) error
	CloseParent(ctx context.Context, issue int, summary string) error
	DeleteBranch(ctx context.Context, branch string) error
}

type Spawner interface {
	Running() decide.Running
	Spawn(ctx context.Context, d decide.Decision) error
}

func Iterate(ctx context.Context, a Adapter, s Spawner, w io.Writer) error {
	snap, err := a.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("snapshot: %w", err)
	}
	ds := decide.Decide(snap, s.Running())
	return perform(ctx, a, s, snap, ds, w)
}

func perform(ctx context.Context, a Adapter, s Spawner, snap decide.Snapshot, ds []decide.Decision, w io.Writer) error {
	results := make([]string, len(ds))
	var errs []error
	for i, d := range ds {
		err := act(ctx, a, s, snap, d)
		switch {
		case d.Action == "skip":
		case err != nil:
			results[i] = "error: " + err.Error()
			errs = append(errs, fmt.Errorf("%s #%d: %w", d.Kind, d.Number, err))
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
	case d.Action == "merge":
		return a.Merge(ctx, d.Number, sha(snap, d.Number))
	case d.Action == "merge stacked":
		return a.MergeStacked(ctx, d.Number, sha(snap, d.Number))
	case d.Action == "close parent":
		return a.CloseParent(ctx, d.Number, d.Detail)
	case d.Action == "delete branch":
		return a.DeleteBranch(ctx, d.Detail)
	}
	return fmt.Errorf("unknown action %q", d.Action)
}

func sha(snap decide.Snapshot, n int) string {
	for _, p := range snap.PRs {
		if p.Number == n {
			return p.SHA
		}
	}
	return ""
}

func report(w io.Writer, ds []decide.Decision, results []string) {
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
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
		result := "-"
		if i < len(results) && results[i] != "" {
			result = results[i]
		}
		fmt.Fprintf(tw, "%s\t#%d\t%s\t%s\t%s\n", d.Kind, d.Number, seen, decision, result)
	}
	tw.Flush()
}
