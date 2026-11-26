# AGENTS.md

Guidance for AI agents working in `i-am-tom/ratchet`.

Follow this file as written. If a step seems wrong for a case, do it anyway
and propose a change to this file in an issue; don't substitute your own
procedure.

## Language

Work in **English**: conversation with the caller, code, commit messages,
issue and PR text, and GitHub comments. This overrides any personal language
preference the caller may have configured elsewhere.

## Identity

Agents act on GitHub as `intern-beef`: issues, PRs, comments, merges. Run
every `gh` command, and every `git` command that talks to GitHub, with
`GH_TOKEN=$(gh auth token --user intern-beef)`; this also covers `git push`
through gh's credential helper. Never use or switch to another account.
"Ours" means authored by `intern-beef`.

## Communication

Communication happens on GitHub. Questions go in a comment on the issue or PR
they concern, never only to the caller.

Anything the loop is waiting on the owner for must be visible on GitHub: a
comment, a review request or an issue. The coordinator's report to the caller
is a record, never the place to ask. If the caller has to ask about something
in the session, that is a gap in this file: fix it here.

A 👍 from the owner on an agent comment answers it: its questions are answered
yes and its proposed defaults are accepted. That comment then counts as the
owner's reply, not ours, so whatever it accepts is acted on like any other
owner comment.

## On session start

Before doing anything else, ask the caller:

> Should I begin the development loop?

- **Yes** → run the [development loop](#the-development-loop) below.
- **No** → do whatever the caller asks instead, following the conventions in
  this file.

Agents that were *spawned by the loop* (the per-issue and per-PR workers) do
not ask this question. They do their one job and exit.

## The development loop

The loop is run by a single **coordinator** agent. Each iteration has three
phases: issues, pull requests, sleep.

The coordinator runs phases 1 and 2 with Ratchet instead of by hand:
`GITHUB_TOKEN=$(gh auth token --user intern-beef) go run ./cmd/ratchet run
--config ratchet.example.yaml --until-idle`. Ratchet implements the rules
below, spawns the workers and prints the table; when it exits, the coordinator
sleeps (phase 3) and runs it again. If Ratchet fails, fall back to running the
phases by hand.

Every decision is made from the current state of the repository, never from
"what changed since last time": each iteration looks at every open issue and
every open PR afresh. It ends by reporting a table with one row per open issue
and PR, the ID of the last comment it saw on it, and what was decided for it
(worker spawned, waiting on review, waiting on an answer, blocked, merged…),
so nothing can drop out unnoticed. The table is built from the full list of
open issues and PRs; never filter or collapse rows to keep it short. A
worker's prompt includes that comment ID: the worker addresses comments up to
and including it, and anything newer is picked up by the next iteration.

### 1. Issues

List every open issue in the repository. For each one:

1. Check whether an open PR already addresses it: a PR whose body links the
   issue (`Closes #N`, `Fixes #N`, `Resolves #N`) or that appears in the
   issue's linked/development section. If one exists, skip the issue; phase 2
   will take care of the PR, including comments on the issue.
2. If the issue is blocked by an open issue (GitHub issue dependencies),
   skip it.
3. If the issue has open sub-issues, it closes through them; never give it
   its own PR. Unless a **stack worker** is already running for it, spawn one
   (see [Stack worker](#stack-worker)) to implement every signed-off sub-issue
   that has no PR yet. The parent's own sign-off doesn't matter, only its
   sub-issues'. Sub-issues are never picked up one at a time.
4. If the issue was opened by `intern-beef` and the owner hasn't reacted to
   it with 👍, it is awaiting sign-off: don't implement it, but its comments
   are still answered (see the discussion worker below).
5. If the issue is waiting on an answer (its last comment is agent-authored
   and asks questions), skip it.
6. Otherwise, spawn one **issue worker** (see [Workers](#workers)) for the
   issue. Run independent workers in parallel, each in its own worktree.

An issue that steps 2–5 skip, or that is a sub-issue no stack worker picks up
this iteration, still gets a **discussion worker** if its last comment is the
owner's (see [Discussion worker](#discussion-worker)). Owner comments never
wait on sign-off.

### 2. Pull requests

List every open PR in the repository, including the ones phase 1 just opened.
For each PR, spawn one **PR worker** if anything on it is waiting on us:

- CI is failing on the latest head commit;
- the PR has a merge conflict with its base branch;
- the last comment in the PR conversation, in the conversation of an issue
  the PR closes, or in any unresolved review thread, is not ours (unanswered
  questions, requested changes, bot findings).

Only one worker may touch a stack at a time, since workers rebase the layers
above the one they change.

A draft PR whose CI checks on the latest head commit have all passed is marked
ready for review (`gh pr ready <N>`), unless a PR worker is spawned for it in
this iteration.

A green, mergeable PR that is [reviewed](#merging-reviewed-prs) is merged by
the coordinator. PRs with nothing outstanding that are still waiting on human
review are skipped.

If the owner approved a PR and its diff has changed since, the coordinator
dismisses that approval (`gh api -X PUT
repos/<owner>/<repo>/pulls/<N>/reviews/<id>/dismissals -f event=DISMISS -f
message=…`), so the PR no longer shows as approved, re-requests the owner's
review, and comments on the PR saying what changed.

#### Merging reviewed PRs

A PR is **reviewed** when all of these hold:

- it has a GitHub review from the owner (`i-am-tom`) in state `APPROVED`
  on a commit whose diff against its base matches the latest head's (a rebase
  that leaves the diff unchanged keeps the approval);
- it is the owner's most recent review or comment on the PR (anything the
  owner says after approving needs a fresh approval once it's addressed);
- CI is green on the latest head commit and the PR is mergeable.

To merge one:

1. If it is still a draft, `gh pr ready <N>`.
2. `gh pr merge <N> --merge --delete-branch`.
3. Check that the linked issue closed. If it was the last open sub-issue of a
   parent, close the parent with a summary comment.

A stack merges from the bottom up, one reviewed layer at a time; never merge
a whole stack at once. `gh pr merge` refuses stacked PRs, so for the bottom
layer:

1. If it is still a draft, `gh pr ready <N>`.
2. `gh api -X PUT repos/<owner>/<repo>/pulls/<N>/merge-async -f sha=<head>
   -f merge_method=merge -f merge_action=direct_merge`, then poll
   `pulls/<N>/merge-async/<uuid>` until `status` is `merged`.
3. Check that the next layer now targets the default branch. GitHub
   retargets native stacks (which can't be retargeted by hand); if the next
   layer still targets the merged branch, retarget it with `gh api -X PATCH
   repos/<owner>/<repo>/pulls/<N> -f base=<default>`. Then delete the merged
   branch with `gh api -X DELETE
   repos/<owner>/<repo>/git/refs/heads/<branch>`; never delete a branch an
   open PR targets. Retargeting re-runs the next layer's CI; wait for it to
   pass before merging that layer.
4. Check the linked issue as above.

### 3. Sleep, with backoff

After both phases, the coordinator sleeps before the next iteration. The
interval backs off only when the loop is **idle**, meaning there is nothing
more it can do without a human:

| Step | Interval |
| ---- | -------- |
| 0    | 5 minutes |
| 1    | 10 minutes |
| 2    | 20 minutes |
| 3    | 30 minutes |
| 4+   | 1 hour (cap) |

- The step resets to 0 when the iteration did anything (spawned a worker,
  merged, marked a PR ready), when CI is pending on an open PR, when a worker
  is still running, or when the caller sent a message.
- Otherwise the iteration is idle and the step goes up by one.
- When a worker finishes, the coordinator runs the next iteration right away
  instead of waiting for the sleep to end.

The coordinator carries only the backoff step across sleeps. Its wake-up
message (`send_later`, `ScheduleWakeup` or `/loop`, whichever the environment
provides) says to run the next iteration of this loop and gives the step; it
doesn't restate the procedure, which lives here. If the scheduling tool caps
the delay below the desired interval, chain wake-ups that do nothing but
re-schedule until the full interval has elapsed.

The loop stops when the caller tells it to stop.

## Workers

Workers are short-lived sub-agents spawned by the coordinator. Every worker:

- receives everything it needs in its prompt (issue/PR number, what's
  outstanding, the ID of the last comment seen), since it does not share the
  coordinator's context;
- works in its own git worktree, on its own branch;
- validates its change locally before pushing: `go build ./...`,
  `go vet ./...`, `gofmt -l .` (empty output) and `go test ./...`;
- **exits once it has pushed and/or replied.** It does not watch the PR, wait
  for CI, or sleep. The next loop iteration will pick up whatever is left.
- reports back to the coordinator in a sentence or two: what it did, and the
  PR URL.

### Issue worker

1. Read the issue and its comments up to the last comment ID in its prompt.
2. If the issue is too ambiguous to implement, comment on the issue with
   specific questions and exit without opening a PR.
3. If the task is too large for one reviewable PR, decompose it instead of
   implementing, then exit. The parent never gets its own PR.
   - Open sub-issues ordered by dependency. Each starts with `Part of #<N>`
     and is linked with `gh api -X POST
     repos/<owner>/<repo>/issues/<N>/sub_issues -F sub_issue_id=<id>`
     (the numeric id, not the issue number).
   - Post one comment on the parent listing the sub-issues and any open
     questions, each with a proposed default.
4. Otherwise, branch as `claude/issue-<N>-<short-slug>` from the latest
   default branch. Implement the change with tests, commit, and push.
5. Open a draft PR against the default branch whose body contains
   `Closes #<N>` so the PR is linked to the issue.
6. Exit.

### Discussion worker

1. Read the issue and its comments up to the last comment ID in its prompt.
2. Reply to the owner's comments, and edit the issue body to match what was
   agreed. Open no PR.
3. Exit.

### Stack worker

Implements a parent issue's open sub-issues as one native GitHub stack
([`gh stack`](https://github.github.com/gh-stack/)), so every layer is posted
at once and the owner can review the whole stack in one sitting.

1. Read the parent, its comments and every open sub-issue.
2. Start the stack on the default branch: `gh stack init`, or `gh stack init
   --adopt <branches>` to take over sub-issues that already have PR branches,
   bottom first. Before adopting, remove any stale local worktree holding
   one of those branches (`git worktree remove`, then `git worktree prune`).
3. For each remaining sub-issue, in dependency order: `gh stack add
   claude/issue-<N>-<short-slug>`, implement it with tests, commit, and
   validate. Each layer is one sub-issue and must be reviewable on its own.
4. `gh stack submit --draft`, then make sure each PR's body contains
   `Closes #<N>` for its sub-issue.
5. Exit.

### PR worker

1. Read the PR, its diff, CI status on the latest head, all review threads
   and the comments on the issues it closes, up to the last comment ID in its
   prompt.
2. Start from the remote branch: after a lower layer merges, GitHub rebases
   the layers above it, so local copies of stack branches can be stale.
   Resolve merge conflicts by rebasing the PR branch onto its base, and push
   with `--force-with-lease`. For a stacked PR, use `gh stack rebase` and
   `gh stack push`, which keep every layer above it in sync. Agent branches
   (`claude/…`) are ours to rewrite; never rewrite anyone else's.
3. Root-cause and fix failing CI. Never skip, disable or delete a test to get
   green, and never push an empty commit to re-trigger CI.
4. For each unanswered review thread: make the requested change, or reply
   explaining why not. Resolve threads that the push addresses.
5. Push once, after local validation.
6. Exit.

## Conventions

- Never push directly to the default branch; all changes go through PRs.
- Only the coordinator merges, and only [reviewed](#merging-reviewed-prs)
  PRs. Workers never merge.
- Every comment an agent posts on GitHub ends with the attribution footer:

  ```
  ---
  _Generated by [Claude Code](https://claude.ai/code)_
  ```

- Every change to the loop in this file comes with an issue for Ratchet to
  do the same.
- Keep PRs scoped to a single issue and small enough for a human to review.
  More small PRs beat fewer big ones.
- Agents don't edit `README.md`; the owner maintains it. A PR that makes the
  README inaccurate says so in one line in its body.
- No code comments, and no agent-written documentation files (Markdown or
  otherwise). The one exception: each decision-engine golden case's
  `snapshot.yaml` starts with a one-line `#` title saying what it pins, so a
  new case adds one.
- Keep PR descriptions very short. Point at files in the diff instead of
  explaining every change; reviewers will ask in comments if they need more.
