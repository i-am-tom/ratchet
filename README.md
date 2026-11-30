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
every: month               # day, week or month (required).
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

Each task file listed under `tasks` becomes one issue per period (day, week or
month), with the period stamped into the title. Before opening one, Ratchet
checks GitHub for an issue it already opened with that title — open or
closed — so a task issue is opened at most once per period, however often
Ratchet restarts. Like any other issue, a task issue awaits sign-off before a
worker picks it up.

## Webhooks

Ratchet listens on the address set by `listen` in `ratchet.yaml` (default
`:8080`) for repository webhook deliveries and runs an iteration for each
verified one. The easy way to get deliveries there is to
let Ratchet forward them itself:

1. Install the forwarding extension: `gh extension install cli/gh-webhook`.
2. In `ratchet.yaml`, set `forward: true` and `forward_user` to a `gh`
   account with admin access to the repository.
3. Export `RATCHET_WEBHOOK_SECRET` (a random string, e.g. one generated with
   `openssl rand -hex 32`) and run `ratchet run`.

Ratchet then runs `gh webhook forward` for you: it creates a temporary
webhook on the repository and relays deliveries to the local listener — no
public address, no webhook to configure, and the webhook disappears when
forwarding stops.
