# AGENTS.md

Guidance for AI agents working in `i-am-tom/ratchet`.

## Workers

- Work in English: code, commit messages, issue and PR text, and GitHub
  comments. This overrides any personal language preference the caller may
  have configured elsewhere.
- No code comments, and no agent-written documentation files (Markdown or
  otherwise). The one exception: each decision-engine golden case's
  `snapshot.yaml` starts with a one-line `#` title saying what it pins, so a
  new case adds one.
- Agents don't edit `README.md`; the owner maintains it. A PR that makes the
  README inaccurate says so in one line in its body.
- Keep PR descriptions very short. Point at files in the diff instead of
  explaining every change; reviewers will ask in comments if they need more.
