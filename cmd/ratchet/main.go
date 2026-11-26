package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/i-am-tom/ratchet/internal/config"
	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/github"
	"github.com/i-am-tom/ratchet/internal/loop"
	"github.com/i-am-tom/ratchet/internal/worker"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], "https://api.github.com/graphql", os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, api string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "once" {
		return once(ctx, args[1:], api, stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: ratchet once [--config path] [--dry-run]")
	return 2
}

func once(ctx context.Context, args []string, api string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("once", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "ratchet.yaml", "config file")
	dry := fs.Bool("dry-run", false, "print the decisions without acting on them")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, gh, err := setup(ctx, *path, api)
	if err == nil && *dry {
		err = loop.DryRun(ctx, gh, decide.Running{}, stdout)
	} else if err == nil {
		s := spawner(cfg)
		if err = s.GC(ctx); err == nil {
			err = loop.Iterate(ctx, gh, s, stdout)
			wait(ctx, s)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "ratchet:", err)
		return 1
	}
	return 0
}

func setup(ctx context.Context, path, api string) (*config.Config, *github.Client, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, nil, err
	}
	gh, err := github.New(ctx, api, cfg)
	return cfg, gh, err
}

func spawner(cfg *config.Config) *worker.Spawner {
	w := worker.Worktrees{Checkout: cfg.Checkout, Branch: "main"}
	return worker.New(w, cfg.Worker.Command, cfg.Worker.MaxParallel, worker.Prompt(cfg.Repo))
}

func busy(r decide.Running) bool {
	return len(r.Issues)+len(r.PRs)+len(r.Stacks) > 0
}

func wait(ctx context.Context, s *worker.Spawner) {
	for busy(s.Running()) {
		select {
		case <-s.Exited:
		case <-ctx.Done():
			return
		}
	}
}
