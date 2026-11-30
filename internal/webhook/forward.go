package webhook

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const events = "check_suite,issue_comment,issue_dependencies,issues,pull_request,pull_request_review,pull_request_review_comment,pull_request_review_thread,push,sub_issues"

const maxBackoff = 5 * time.Minute

var killDelay = 5 * time.Second

func Forward(ctx context.Context, repo, user, url, secret string, stderr io.Writer) {
	forward(ctx, "gh", repo, user, url, secret, 5*time.Second, stderr)
}

func forward(ctx context.Context, gh, repo, user, url, secret string, backoff time.Duration, stderr io.Writer) {
	delay := backoff
	for ctx.Err() == nil {
		start := time.Now()
		if err := run(ctx, gh, repo, user, url, secret, stderr); err != nil && ctx.Err() == nil {
			fmt.Fprintf(stderr, "ratchet: gh webhook forward: %v (restarting in %s)\n", err, delay)
		}
		if time.Since(start) > maxBackoff {
			delay = backoff
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
		delay = min(2*delay, maxBackoff)
	}
}

func run(ctx context.Context, gh, repo, user, url, secret string, stderr io.Writer) error {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GITHUB_TOKEN=") && !strings.HasPrefix(kv, "GH_TOKEN=") {
			env = append(env, kv)
		}
	}

	auth := exec.CommandContext(ctx, gh, "auth", "token", "--user", user)
	auth.Env = env
	auth.Stderr = stderr
	token, err := auth.Output()
	if err != nil {
		return fmt.Errorf("gh auth token --user %s: %w", user, err)
	}

	var buf bytes.Buffer
	cmd := exec.CommandContext(ctx, gh, "webhook", "forward", "--repo="+repo, "--events="+events, "--url="+url, "--secret="+secret)
	cmd.Env = append(env, "GH_TOKEN="+strings.TrimSpace(string(token)))
	cmd.Stderr = io.MultiWriter(stderr, &buf)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var kill *time.Timer
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		kill = time.AfterFunc(killDelay, func() { syscall.Kill(-pid, syscall.SIGKILL) })
		return syscall.Kill(-pid, syscall.SIGINT)
	}
	err = cmd.Run()
	if kill != nil {
		kill.Stop()
	}
	if err != nil && ctx.Err() == nil && strings.Contains(buf.String(), "Hook already exists") {
		deleteHooks(ctx, gh, repo, cmd.Env, stderr)
	}
	return err
}

func deleteHooks(ctx context.Context, gh, repo string, env []string, stderr io.Writer) {
	list := exec.CommandContext(ctx, gh, "api", "repos/"+repo+"/hooks", "--jq", `.[] | select(.name == "cli") | .id`)
	list.Env = env
	list.Stderr = stderr
	out, err := list.Output()
	if err != nil {
		fmt.Fprintf(stderr, "ratchet: listing %s hooks: %v\n", repo, err)
		return
	}
	for _, id := range strings.Fields(string(out)) {
		del := exec.CommandContext(ctx, gh, "api", "--method=DELETE", "repos/"+repo+"/hooks/"+id)
		del.Env = env
		del.Stderr = stderr
		if err := del.Run(); err != nil {
			fmt.Fprintf(stderr, "ratchet: deleting leftover hook %s on %s: %v\n", id, repo, err)
		} else {
			fmt.Fprintf(stderr, "ratchet: deleted leftover cli hook %s on %s\n", id, repo)
		}
	}
}
