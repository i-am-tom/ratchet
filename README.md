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
trusted: [you, a-reviewer] # Accounts whose issues and comments are treated as
                           # tasks, who sign off issues (with the `ready`
                           # label) and whose reviews count as approval.
                           # Default: [].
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
tasks:                     # Issues Ratchet opens on a schedule, one file per
  - tasks/audit.yaml       # task; relative paths resolve against this file.
                           # Default: [].
```

Each task file defines one issue:

```yaml
title: Audit the docs      # Title of the issue (required); the period is
                           # appended, e.g. "Audit the docs (2026-01)".
every: month               # day, week or month (required). Periods are
                           # UTC calendar days, ISO weeks and calendar
                           # months, so a new one starts at midnight UTC.
body: |                    # Body of the issue. Default: "".
  Check the documentation for drift against the code.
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

## Scheduled tasks

Each task file listed under `tasks` becomes one issue per period (day, week or month,
UTC), with the period stamped into the title. Before opening one, Ratchet
checks GitHub for an issue it already opened with that title — open or
closed — so a task issue is opened at most once per period, however often
Ratchet restarts. Task issues don't await sign-off: writing the task file is
the sign-off.

## Webhooks

With `RATCHET_WEBHOOK_SECRET` set, Ratchet listens on `listen` for repository
webhook deliveries and runs an iteration for each verified one. For local
development, set `forward: true` and `forward_user` to have Ratchet run
`gh webhook forward` itself.
