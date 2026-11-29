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
	"runtime/debug"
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		stop()
	}()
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
	fmt.Fprintln(stdout, banner())
	cfg, gh, err := setup(ctx, *path, api)
	if err == nil && *dry {
		err = loop.DryRun(ctx, gh, decide.Running{}, stdout)
	} else if err == nil {
		s := spawner(cfg, gh, stderr)
		if err = s.GC(ctx); err == nil {
			err = s.Check(ctx)
		}
		if err == nil {
			_, err = loop.Iterate(ctx, gh, s, stdout)
			drain(s, s.Exited, stderr)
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
	s := spawner(cfg, gh, stderr)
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
	if len(cfg.Tasks) > 0 {
		go tick(ctx, events)
	}
	fmt.Fprintln(stdout, banner())
	refresh := loop.Terminal(stdout)
	loop.Run(ctx, func(ctx context.Context) (bool, error) {
		if refresh {
			fmt.Fprintf(stdout, "\x1b[H\x1b[2J%s · updated %s\n\n", banner(), time.Now().Format(time.TimeOnly))
		}
		return loop.Iterate(ctx, gh, s, stdout)
	}, events, *untilIdle, stderr)
	drain(s, events, stderr)
	return 0
}

// tick nudges the loop just after each UTC midnight, when a scheduled task
// can become due without any webhook arriving.
func tick(ctx context.Context, events chan<- struct{}) {
	for {
		next := time.Now().Truncate(24 * time.Hour).Add(24*time.Hour + time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}
}

func banner() string {
	v, rev, dirty := "devel", "", false
	if bi, ok := debug.ReadBuildInfo(); ok {
		if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			v = bi.Main.Version
		}
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				rev = s.Value
			case "vcs.modified":
				dirty = s.Value == "true"
			}
		}
	}
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if dirty {
		rev += "+dirty"
	}
	if rev != "" {
		v += " (" + rev + ")"
	}
	return "ratchet " + v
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

func spawner(cfg *config.Config, gh *github.Client, stderr io.Writer) *worker.Spawner {
	w := worker.Worktrees{Checkout: cfg.Checkout, Branch: "main", Token: cfg.Token}
	s := worker.New(w, cfg.Worker.Command, cfg.Worker.MaxParallel, worker.Prompt(cfg.Repo, gh), gh)
	s.Stderr = stderr
	s.PRBody = cfg.PRBody
	return s
}

func busy(r decide.Running) bool {
	return len(r.Issues)+len(r.PRs)+len(r.Stacks) > 0
}

func drain(s *worker.Spawner, exited <-chan struct{}, stderr io.Writer) {
	if !busy(s.Running()) {
		return
	}
	fmt.Fprintln(stderr, "ratchet: waiting for running workers; signal again to exit immediately")
	for busy(s.Running()) {
		<-exited
	}
}
