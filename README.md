# Ratchet

Ratchet is a GitHub-based tool for running agent-driven development loops.
You write issues, and Ratchet deploys clankers to solve them. You leave
feedback, Ratchet deploys more to update the code. Once CI's green and you've
approved the PR, Ratchet merges it for you.

## Requirements

- Go 1.25+
- A GitHub token in `GITHUB_TOKEN`, for the account the loop acts as
- The [`gh`](https://cli.github.com/) CLI, if you use webhook forwarding

## Quick start

Create `ratchet.yaml`:

```yaml
repo: you/your-repo        # The repository to run on, as owner/name (required).
owner: you                 # The human who signs off issues (with the `ready`
                           # label) and reviews PRs. Always treated as trusted.
trusted: [you, a-reviewer] # Accounts whose issue and PR comments are treated
                           # as tasks. Default: [].
checkout: .                # Path to a local clone of the repository; worktrees
                           # are created under its .ratchet/worktrees/.
                           # `~` is expanded.
worker:
  command: [claude, -p, --allowedTools, "Bash(go:*) Edit Write Read"]
                           # The worker command (required); the prompt is
                           # passed on stdin.
  max_parallel: 4          # Maximum number of workers running at once.
                           # Default: 4.
listen: :8080              # Address for the webhook listener. Default: :8080.
forward: false             # Forward repository webhooks to the listener via
                           # `gh webhook forward`. Default: false.
forward_user: you          # The gh account used to forward webhooks
                           # (required if forward is true).
```

Then run the loop:

```sh
GITHUB_TOKEN=$(gh auth token) ratchet run --config ratchet.yaml
```

## Commands

```
ratchet once [--config path] [--dry-run]
ratchet run  [--config path] [--until-idle]
```

- `once` runs a single iteration and exits. `--dry-run` prints the decisions
  without acting on them.
- `run` keeps the loop running until interrupted. `--until-idle` exits once
  only a human can unblock the loop.

The config path defaults to `ratchet.yaml`.

## Environment variables

- `GITHUB_TOKEN` (required): the token Ratchet acts with.
- `RATCHET_WEBHOOK_SECRET` (required if the webhook listener is used): the
  secret webhook deliveries are verified against. Without it, the loop still
  runs, driven only by startup and worker exits.

## Webhooks

With `RATCHET_WEBHOOK_SECRET` set, Ratchet listens on `listen` for repository
webhook deliveries and runs an iteration for each verified one. For local
development, set `forward: true` and `forward_user` to have Ratchet run
`gh webhook forward` itself.
