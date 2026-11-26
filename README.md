# Ratchet

Ratchet runs an autonomous development loop over a GitHub repository. Each
iteration it takes a snapshot of the repository's open issues and pull
requests, decides what every one of them needs, and acts: it spawns AI workers
to implement issues or address review feedback, posts their comments, opens
draft PRs, marks reviewed PRs ready, and merges approved PRs whose CI is
green.

Workers run in their own git worktrees under `.ratchet/worktrees/`, so many
can work in parallel without stepping on each other. Ratchet handles all git
and GitHub plumbing for them: committing, pushing, opening PRs and posting
comments.

The loop is event-driven: Ratchet iterates on startup, on each verified
webhook delivery and whenever a worker exits, and makes no API calls while the
repository is idle.

## Requirements

- Go 1.25+
- A GitHub token in `GITHUB_TOKEN`, for the account the loop acts as
- The [`gh`](https://cli.github.com/) CLI, if you use webhook forwarding

## Quick start

Create `ratchet.yaml`:

```yaml
repo: you/your-repo
owner: you
checkout: .
worker:
  command: [claude, -p, --allowedTools, "Bash(go:*) Edit Write Read"]
  max_parallel: 4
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

## Configuration

| Key                   | Required | Default   | Meaning                                                                    |
| --------------------- | -------- | --------- | -------------------------------------------------------------------------- |
| `repo`                | yes      |           | The repository to run on, as `owner/name`.                                 |
| `owner`               | no       |           | The human who signs off issues (with the `ready` label) and reviews PRs. Always treated as trusted. |
| `trusted`             | no       | `[]`      | Accounts whose issue and PR comments are treated as tasks.                 |
| `checkout`            | no       |           | Path to a local clone of the repository; worktrees are created under its `.ratchet/worktrees/`. `~` is expanded. |
| `worker.command`      | yes      |           | The worker command; the prompt is passed on stdin.                         |
| `worker.max_parallel` | no       | `4`       | Maximum number of workers running at once.                                 |
| `listen`              | no       | `:8080`   | Address for the webhook listener.                                          |
| `forward`             | no       | `false`   | Forward repository webhooks to the listener via `gh webhook forward`.      |
| `forward_user`        | if `forward` |       | The `gh` account used to forward webhooks.                                 |

Environment variables:

- `GITHUB_TOKEN` (required): the token Ratchet acts with.
- `RATCHET_WEBHOOK_SECRET` (required if the webhook listener is used): the
  secret webhook deliveries are verified against. Without it, the loop still
  runs, driven only by startup and worker exits.

## Webhooks

With `RATCHET_WEBHOOK_SECRET` set, Ratchet listens on `listen` for repository
webhook deliveries and runs an iteration for each verified one. For local
development, set `forward: true` and `forward_user` to have Ratchet run
`gh webhook forward` itself. The relevant events are `check_suite`,
`issue_comment`, `issue_dependencies`, `issues`, `pull_request`,
`pull_request_review`, `pull_request_review_comment`,
`pull_request_review_thread`, `push` and `sub_issues`.

## License

See [LICENSE](LICENSE).
