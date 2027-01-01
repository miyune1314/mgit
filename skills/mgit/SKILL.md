---
name: mgit
description: Use mgit (tiny git-like CLI over the GitHub Git Data API) to clone, status, diff, push, pull, branch, log, create repos, and manage PRs/issues/releases without a local .git directory or git binary. Prefer --json output when scripting or when an agent will parse the result.
---

# mgit

One static binary, one API token (`MGIT_TOKEN` or `GITHUB_TOKEN`;
inside Muse a stored PAT is injected via credential surrogate
and never read or printed). `MGIT_API_BASE` overrides the API root
(GitHub Enterprise / tests). Working copies carry a `.mgit.json`
(base commit + blob SHA per file) instead of `.git`.

## Commands

```bash
mgit clone OWNER/REPO [DIR] [--branch B]
mgit init  OWNER/REPO [DIR] [--branch B]     # attach existing/empty dir
mgit status [DIR] [--json]
mgit diff   [DIR] [--json]                   # unified diff vs base
mgit branch [DIR|OWNER/REPO] [--json]
mgit push   [DIR] -m "message" [--branch B] [--json]
mgit pull   [DIR] [--force] [--json]         # refuses over local changes
mgit log    OWNER/REPO [--branch B] [-n N] [--json]
mgit create OWNER/REPO [--private|--public] [--description X] [--json]
mgit pr create OWNER/REPO --title T --head B [--base main]
               [--body TEXT | --body-file F] [--reviewer USER] [--json]
mgit pr list   OWNER/REPO [--state open|closed|all] [--json]
mgit pr review OWNER/REPO#N --reviewer USER [--json]
mgit pr merge  OWNER/REPO#N [--squash|--rebase] [--json]
mgit pr view|close OWNER/REPO#N [--json]
mgit pr comment OWNER/REPO#N --body TEXT [--body-file F] [--json]
mgit issue create OWNER/REPO --title T [--body TEXT | --body-file F] [--json]
mgit issue list   OWNER/REPO [--state open|closed|all] [--json]
mgit issue view|close|reopen OWNER/REPO#N [--json]
mgit issue comment OWNER/REPO#N --body TEXT [--body-file F] [--json]
mgit release create OWNER/REPO TAG [--name X] [--notes TEXT | --notes-file F]
               [--prerelease] [--draft] [--json]
mgit release list OWNER/REPO [--limit N] [--json]
mgit repo list OWNER [--limit N] [--json]
mgit repo view OWNER/REPO [--json]
mgit actions list OWNER/REPO [--limit N] [--branch B] [--status S] [--json]
mgit tag list OWNER/REPO [--limit N] [--json]
mgit whoami [--json]                         # authenticated user
mgit completion bash|zsh|fish|powershell     # shell completion script
mgit plugin list [--json]                    # mgit-* external subcommands
mgit api   METHOD PATH [JSON_FILE]           # raw GitHub API passthrough
mgit config [--json]                         # effective config
```

Unknown commands dispatch to plugins: an executable `mgit-<cmd>` in
`$MGIT_PLUGIN_DIR` (`~/.config/mgit/plugins`) or on `$PATH`, git-style,
with `MGIT_VERSION`/`MGIT_PLUGIN=1`/`MGIT_JSON=1` in its environment.
Built-ins always win.

## Structured output

Every command accepts `--json` (before or after the command) and
then prints exactly one JSON object to stdout; errors go to stderr
as `{"error": "..."}` with a non-zero exit. Parse stdout, check the
exit code. Useful shapes:

- `status`: `{owner, repo, branch, base_sha, clean, modified[], added[], deleted[]}`
- `push`: `{pushed, sha, branch, message, modified[], added[], deleted[]}`
  (`pushed:false, reason:"no changes"` when clean)
- `pull`: `{pulled, up_to_date, sha, updated[], removed[], renamed[{from,to}], unchanged}`
- `pr list` / `issue list` / `repo list` / `log` / `branch`:
  `{owner, repo, ..., pull_requests[]|issues[]|repositories[]|commits[]|branches[]}`
- `pr merge`: `{merged, number, method, sha}`; `pr create`: `{number, url, reviewers[]}`

`mgit api` always prints `{"status": N, "body": ...}` — use it for
anything without a dedicated command instead of writing API scripts.

## Config defaults

`$MGIT_CONFIG` or `~/.config/mgit/config.json`; env vars and flags
win over config. Fields: `author_name`, `author_email`,
`default_branch` (init / pr base), `json` (default structured
output; `--no-json` overrides), `ignore_dirs` / `ignore_files` /
`ignore_suffixes` extending the built-in ignores, and
`signing_key` (SSH commit-signing key path; `"off"` disables).
See `config.example.json` in the repo. `mgit config` shows what
is in effect, including the resolved `signing_key`.

## Gotchas

- **Commits are SSH-signed when a key is available** (v0.14.0+):
  `push` looks up `$MGIT_SIGNING_KEY`, then config `signing_key`,
  then `~/.ssh/miyune_signing_ed25519` / `~/.ssh/id_ed25519`
  (unencrypted ed25519 only; a leading `~/` expands). Signed
  commits show as Verified on GitHub. `MGIT_SIGNING_KEY=off`
  (or `"signing_key": "off"`) disables; no usable key means the
  push proceeds unsigned. `mgit config` reports the effective
  `signing_key`.
- **mgit reads `.gitignore`** (v0.13.0+): per-directory files,
  directory rules, wildcards, `**`, negation, anchored patterns.
  Generated output (Hexo `public/`, build dirs) is excluded from
  status/push automatically and left on disk; tracked files are
  exempt. Built-in ignores also apply: `.git/`, `node_modules/`,
  `__pycache__/`, `.wrangler/`, `.DS_Store`, `*.pyc`,
  `.mgit.json`, plus config `ignore_*`.
- **No merge/rebase.** If the remote moved, push refuses; pull,
  re-apply, push. `pull` refuses over local changes unless
  `--force` (which overwrites them).
- `push --branch B` creates branch B from your base commit and
  makes it the checkout's current branch — the fork + PR flow is:
  clone upstream, push `--branch fix-x` to your fork checkout, then
  `pr create UPSTREAM --head youruser:fix-x`.
- Private-repo forks stay private; listing them needs the
  authenticated endpoint (`mgit repo list YOURUSER` handles this,
  the public `/users/...` endpoint does not show private repos).
- Executable bit is preserved; downloads are 8-way parallel;
  unchanged files are skipped by SHA on push and pull. Pushes
  batch text files inline into tree creation (binary/large files
  upload as deduplicated blobs), mutative requests are serialized
  and paced 1s apart (`MGIT_MUTATIVE_DELAY_MS` tunes), and
  rate-limit responses retry up to 3 times
  (`MGIT_RATE_LIMIT_RETRIES` tunes) with GitHub's documented
  backoff — a push may therefore pause and
  print rate-limit progress on stderr; let it finish instead of
  retrying in parallel. Safe Git Data requests also retry transient
  network failures and HTTP 500/502/503/504 responses; tune this with
  `MGIT_TRANSIENT_RETRIES` (default 3; 0 disables retries). Large
  pushes checkpoint uploaded blobs and completed tree chunks in
  `.mgit-push.json`, and a failed push can be rerun with the same
  changes to resume. This is mgit state: do not commit or delete it
  during a push; deleting it is safe but loses resume progress.
  Oversized files are rejected before mutative requests when they
  exceed GitHub's 100 MB blob limit. Large pushes show file, blob,
  and tree-chunk progress on stderr; small pushes stay quiet.
