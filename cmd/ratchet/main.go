package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/i-am-tom/ratchet/internal/config"
	"github.com/i-am-tom/ratchet/internal/decide"
	"github.com/i-am-tom/ratchet/internal/github"
	"github.com/i-am-tom/ratchet/internal/loop"
	"github.com/i-am-tom/ratchet/internal/webhook"
	"github.com/i-am-tom/ratchet/internal/worker"
)

const grace = 5 * time.Minute

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], "https://api.github.com/graphql", os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, api string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "once" {
		return once(ctx, args[1:], api, stdout, stderr)
	}
	if len(args) > 0 && args[0] == "run" {
		return daemon(ctx, args[1:], api, stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: ratchet once [--config path] [--dry-run]\n       ratchet run [--config path] [--until-idle]")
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
		s := spawner(cfg, gh)
		if err = s.GC(ctx); err == nil {
			err = s.Check(ctx)
		}
		if err == nil {
			_, err = loop.Iterate(ctx, gh, s, stdout)
			wait(ctx, s, s.Exited)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "ratchet:", err)
		return 1
	}
	return 0
}

func daemon(ctx context.Context, args []string, api string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("config", "ratchet.yaml", "config file")
	untilIdle := fs.Bool("until-idle", false, "exit once only a human can unblock the loop")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, gh, err := setup(ctx, *path, api)
	if err != nil {
		fmt.Fprintln(stderr, "ratchet:", err)
		return 1
	}
	s := spawner(cfg, gh)
	if err := errors.Join(s.GC(ctx), s.Check(ctx)); err != nil {
		fmt.Fprintln(stderr, "ratchet:", err)
		return 1
	}
	events := make(chan struct{}, 1)
	if cfg.WebhookSecret != "" {
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			fmt.Fprintln(stderr, "ratchet:", err)
			return 1
		}
		srv := &http.Server{Handler: webhook.Handler(cfg.WebhookSecret, events)}
		go srv.Serve(ln)
		defer srv.Close()
		if cfg.Forward {
			go webhook.Forward(ctx, cfg.Repo, cfg.ForwardUser, localURL(ln.Addr()), cfg.WebhookSecret, stderr)
		}
	}
	go func() {
		for range s.Exited {
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}()
	loop.Run(ctx, func(ctx context.Context) (bool, error) {
		return loop.Iterate(ctx, gh, s, stdout)
	}, events, *untilIdle, stderr)
	ctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	wait(ctx, s, events)
	return 0
}

func localURL(a net.Addr) string {
	t := a.(*net.TCPAddr)
	host := t.IP.String()
	if t.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(t.Port))
}

func setup(ctx context.Context, path, api string) (*config.Config, *github.Client, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, nil, err
	}
	gh, err := github.New(ctx, api, cfg)
	return cfg, gh, err
}

func spawner(cfg *config.Config, gh *github.Client) *worker.Spawner {
	w := worker.Worktrees{Checkout: cfg.Checkout, Branch: "main", Token: cfg.Token}
	return worker.New(w, cfg.Worker.Command, cfg.Token, cfg.Worker.MaxParallel, worker.Prompt(cfg.Repo, gh), gh)
}

func busy(r decide.Running) bool {
	return len(r.Issues)+len(r.PRs)+len(r.Stacks) > 0
}

func wait(ctx context.Context, s *worker.Spawner, exited <-chan struct{}) {
	for busy(s.Running()) {
		select {
		case <-exited:
		case <-ctx.Done():
			return
		}
	}
}
