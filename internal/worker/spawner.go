package worker

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/i-am-tom/ratchet/internal/decide"
)

var ErrFull = errors.New("max_parallel workers running")

type Spawner struct {
	Exited chan struct{}

	worktrees   Worktrees
	command     []string
	token       string
	maxParallel int
	prompt      func(decide.Decision) (string, error)
	mu          sync.Mutex
	running     map[string]decide.Decision
}

func New(w Worktrees, command []string, token string, maxParallel int, prompt func(decide.Decision) (string, error)) *Spawner {
	return &Spawner{
		Exited:      make(chan struct{}, 1),
		worktrees:   w,
		command:     command,
		token:       token,
		maxParallel: maxParallel,
		prompt:      prompt,
		running:     map[string]decide.Decision{},
	}
}

func key(d decide.Decision) (string, error) {
	switch d.Action {
	case "spawn issue worker", "spawn discussion worker":
		return fmt.Sprintf("issue-%d", d.Number), nil
	case "spawn stack worker":
		return fmt.Sprintf("stack-%d", d.Number), nil
	case "spawn PR worker":
		return fmt.Sprintf("pr-%d", d.Number), nil
	}
	return "", fmt.Errorf("not a spawn decision: %q", d.Action)
}

func (s *Spawner) Running() decide.Running {
	s.mu.Lock()
	defer s.mu.Unlock()
	var r decide.Running
	for _, d := range s.running {
		switch d.Action {
		case "spawn issue worker", "spawn discussion worker":
			r.Issues = append(r.Issues, d.Number)
		case "spawn stack worker":
			r.Stacks = append(r.Stacks, d.Number)
		case "spawn PR worker":
			r.PRs = append(r.PRs, d.Number)
		}
	}
	slices.Sort(r.Issues)
	slices.Sort(r.Stacks)
	slices.Sort(r.PRs)
	return r
}

func (s *Spawner) Spawn(ctx context.Context, d decide.Decision) error {
	k, err := key(d)
	if err != nil {
		return err
	}
	prompt, err := s.prompt(d)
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
	s.mu.Unlock()

	if err := s.start(ctx, k, prompt); err != nil {
		err = errors.Join(err, s.worktrees.Remove(ctx, k))
		s.finish(k)
		return err
	}
	return nil
}

func (s *Spawner) start(ctx context.Context, k, prompt string) error {
	dir, err := s.worktrees.Create(ctx, k)
	if err != nil {
		return err
	}
	logs := filepath.Join(s.worktrees.Checkout, ".ratchet", "logs")
	if err := os.MkdirAll(logs, 0o755); err != nil {
		return err
	}
	log, err := os.Create(filepath.Join(logs, k+".log"))
	if err != nil {
		return err
	}
	cmd := s.cmd(context.Background(), dir, prompt)
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		log.Close()
		return err
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			fmt.Fprintf(log, "ratchet: %v\n", err)
		}
		if err := s.worktrees.Remove(context.Background(), k); err != nil {
			fmt.Fprintf(log, "ratchet: %v\n", err)
		}
		log.Close()
		s.finish(k)
	}()
	return nil
}

func (s *Spawner) cmd(ctx context.Context, dir, prompt string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, s.command[0], s.command[1:]...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	cmd.Env = append(os.Environ(), "GH_TOKEN="+s.token)
	return cmd
}

func (s *Spawner) Check(ctx context.Context) (err error) {
	const k = "check"
	dir, err := s.worktrees.Create(ctx, k)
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

func (s *Spawner) finish(k string) {
	s.mu.Lock()
	delete(s.running, k)
	s.mu.Unlock()
	select {
	case s.Exited <- struct{}{}:
	default:
	}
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
