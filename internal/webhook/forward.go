package webhook

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"time"
)

const events = "check_suite,issue_comment,issue_dependencies,issues,pull_request,pull_request_review,pull_request_review_comment,pull_request_review_thread,push,sub_issues"

func Forward(ctx context.Context, repo, url, secret string, stderr io.Writer) {
	forward(ctx, "gh", repo, url, secret, 5*time.Second, stderr)
}

func forward(ctx context.Context, gh, repo, url, secret string, backoff time.Duration, stderr io.Writer) {
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, gh, "webhook", "forward", "--repo="+repo, "--events="+events, "--url="+url, "--secret="+secret)
		cmd.Stderr = stderr
		if err := cmd.Run(); err != nil && ctx.Err() == nil {
			fmt.Fprintln(stderr, "ratchet: gh webhook forward:", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(backoff):
		}
	}
}
