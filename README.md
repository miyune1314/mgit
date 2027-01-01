# mgit

[![CI](https://github.com/zakonet/mgit/actions/workflows/ci.yml/badge.svg)](https://github.com/zakonet/mgit/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/zakonet/mgit)](https://github.com/zakonet/mgit/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/zakonet/mgit)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)


A tiny git-like CLI that talks to GitHub through the Git Data API.
No local `.git` directory, no `git` binary required — one static
binary and an API token.

It exists to stop writing one-off push scripts every time something
needs to land in a repo.

## Install

Download a binary from the
[releases page](https://github.com/zakonet/mgit/releases)
(linux/amd64, linux/arm64, darwin/arm64, windows/amd64), or build
from source:

```bash
go install github.com/zakonet/mgit/cmd/mgit@latest
```

## How it works

`clone` downloads the repo tree file by file and drops a `.mgit.json`
next to your working copy. That file remembers the base commit and the
blob SHA of every file. `status` diffs your files against those SHAs,
`push` uploads only what changed, builds a new tree and commit through
the API, and moves the branch ref. `pull` is incremental too: it asks
the Compare API what changed since your base commit and applies just
that — modified files download, removed files delete (empty
directories pruned), pure renames move locally with no download. When
the compare view can't describe the change exactly (added files,
diverged history, very large change sets), pull falls back to diffing
the full remote tree against `.mgit.json`, still downloading only
changed blobs. `pull --force` additionally restores local edits and
deletions. If the remote moved since your base, push refuses and
tells you to pull first — no merge machinery, on purpose.

Commit author defaults can be overridden with `MGIT_AUTHOR_NAME` /
`MGIT_AUTHOR_EMAIL`, or set once in a config file
(`$MGIT_CONFIG` or `~/.config/mgit/config.json`; env and flags win):

```json
{
  "author_name": "Your Name",
  "author_email": "you@example.com",
  "default_branch": "main",
  "json": false,
  "ignore_dirs": ["dist", "public"],
  "ignore_files": ["db.json"],
  "ignore_suffixes": [".log"],
  "signing_key": "~/.ssh/id_ed25519"
}
```

`ignore_*` entries extend the built-in ignore list. The repo's
`.gitignore` files are honored too (directory rules, wildcards,
`**`, negation, nested files, root-anchored patterns), so
generated output like Hexo's `public/` is excluded automatically;
tracked files are never dropped by an ignore rule.
`mgit config` prints the effective configuration. See
`config.example.json`.

### Commit signing

When an SSH signing key is available, `push` signs the commit
(SSH signature, `git` namespace), so GitHub shows it as Verified
and rulesets requiring signatures accept it. Register the public
key on GitHub as an SSH signing key first. Key lookup, first hit
wins: `$MGIT_SIGNING_KEY`, config `"signing_key"`, then
`~/.ssh/miyune_signing_ed25519` / `~/.ssh/id_ed25519`. A leading
`~/` in an env/config path expands to your home directory. Set
`MGIT_SIGNING_KEY=off` (or `"signing_key": "off"` in config) to
disable; `mgit config` shows the effective `signing_key` (`off`
when disabled, `(none)` when no key was found). Only unencrypted
ed25519 keys are supported; without a usable key, pushes stay
unsigned.

## Auth

Set `MGIT_TOKEN` (or `GITHUB_TOKEN`) to a GitHub token with repo
access; it is sent as a Bearer token and never stored. Without an
env token, mgit falls back to a credential surrogate when running
inside Muse, where the token is injected without being read,
printed, or stored by the tool itself.

```bash
export MGIT_TOKEN=ghp_...
export MGIT_AUTHOR_NAME="Your Name"
export MGIT_AUTHOR_EMAIL="you@example.com"
```

`MGIT_API_BASE` overrides the API root
(default `https://api.github.com`) for GitHub Enterprise or tests.

## Usage

```bash
mgit clone OWNER/REPO [DIR] [--branch B]
mgit init  OWNER/REPO [DIR] [--branch B]   # attach an existing/empty dir
mgit status [DIR]                          # modified/added/deleted vs base
mgit diff  [DIR]                           # unified diff vs base commit
mgit branch [DIR|OWNER/REPO]               # list remote branches (* = current)
mgit push  [DIR] -m "message" [--branch B] # default: branch in .mgit.json
mgit pull  [DIR] [--force]                 # refuses over local changes
mgit log   OWNER/REPO [--branch B] [-n N]
mgit create OWNER/REPO [--private|--public] [--description X]
mgit pr create OWNER/REPO --title T --head B [--base main]
               [--body TEXT | --body-file F] [--reviewer USER]
               # "mgit pr" alone also creates
mgit pr list   OWNER/REPO [--state open|closed|all]
mgit pr review OWNER/REPO#N --reviewer USER [--reviewer USER2]
mgit pr merge  OWNER/REPO#N [--squash|--rebase]
mgit pr view   OWNER/REPO#N
mgit pr comment OWNER/REPO#N --body TEXT [--body-file F]
mgit pr close  OWNER/REPO#N
mgit issue create OWNER/REPO --title T [--body TEXT | --body-file F]
mgit issue list   OWNER/REPO [--state open|closed|all]
mgit issue view   OWNER/REPO#N
mgit issue comment OWNER/REPO#N --body TEXT [--body-file F]
mgit issue close|reopen OWNER/REPO#N
mgit release create OWNER/REPO TAG [--name X] [--notes TEXT | --notes-file F]
               [--prerelease] [--draft]   # "mgit release" alone also creates
mgit release list OWNER/REPO [--limit N]
mgit repo list OWNER [--limit N]          # user or org, newest first
mgit repo view OWNER/REPO
mgit actions list OWNER/REPO [--limit N] [--branch B] [--status S]
mgit tag list OWNER/REPO [--limit N]
mgit whoami                                # authenticated GitHub user
mgit completion bash|zsh|fish|powershell   # shell completion script
mgit plugin list                           # discovered mgit-* plugins
mgit api   METHOD PATH [JSON_FILE]         # raw passthrough, 204-safe
mgit config                                # show effective config
mgit --version
```

### Shell completion

```bash
mgit completion bash > ~/.local/share/bash-completion/completions/mgit
mgit completion zsh  > "${fpath[1]}/_mgit"
mgit completion fish > ~/.config/fish/completions/mgit.fish
mgit completion powershell | Out-String | Invoke-Expression
```

Scripts are static word lists generated from the command registry —
no callback into mgit at completion time.

### Plugins

Git-style external subcommands: `mgit foo ...` runs an executable
named `mgit-foo` from `$MGIT_PLUGIN_DIR`
(`~/.config/mgit/plugins` by default) or `$PATH`, passing args
through verbatim and exiting with the plugin's exit code. Plugins
see `MGIT_VERSION`, `MGIT_PLUGIN=1`, and `MGIT_JSON=1` (when
`--json` was given) in their environment. Built-in commands always
win — a plugin can never shadow one. `mgit plugin list` shows what
was discovered.

Every command accepts `--json` and then prints exactly one JSON
object to stdout (errors as `{"error": "..."}` on stderr, non-zero
exit) — built for scripts and coding agents parsing results.
`status` reports `{clean, modified[], added[], deleted[], base_sha}`,
`push`/`pull` report SHAs and file lists, list commands report
arrays of objects. `--no-json` overrides a config default.

`pr create --reviewer USER` (repeatable, comma-separated ok) requests
review right after opening the PR and prints who is actually recorded.
`issue list` filters out pull requests, which GitHub's issues endpoint
also returns, and shows labels when present. `release create` creates
the tag on the default branch if it does not exist yet. `repo list`
works for users and orgs, most recently updated first, and includes
private repositories when the token can see them.

`push --branch B` creates branch `B` from your base commit if it does
not exist yet, and records it as the checkout's current branch in
`.mgit.json`. `diff` prints a unified diff for modified text files
(the base version is fetched from the API), and lists added, deleted,
and binary files succinctly.

## For agents

`skills/mgit/SKILL.md` is a ready-made agent skill (commands, JSON
shapes, config, gotchas) — point your coding agent at it and it can
drive mgit without rediscovering the CLI.

## Notes / limits

- Ignored locally: `.git/`, `node_modules/`, `__pycache__/`,
  `.wrangler/`, `.DS_Store`, `*.pyc`, `.mgit.json` itself, config
  `ignore_*`, and anything matched by the repo's `.gitignore`
  files (per-directory only; no global excludes file). Ignored
  files are left on disk, just out of status/push; tracked files
  stay tracked even if a pattern matches them.
- Executable bit (`100755`) is preserved both ways.
- Large files download via the raw blob media type.
- Downloads run 8-way parallel; unchanged files are skipped by
  blob SHA on push and pull. Pushes batch text files inline into
  tree creation instead of one blob POST per file, mutative
  requests are serialized and paced 1s apart, and rate-limit
  responses retry per GitHub's guidance (`retry-after`, then
  `x-ratelimit-reset`, then exponential backoff from one minute) —
  pushing hundreds of files no longer trips secondary rate
  limits. `MGIT_MUTATIVE_DELAY_MS` (default 1000; 0 disables
  pacing) and `MGIT_RATE_LIMIT_RETRIES` (default 3; 0 disables
  retries) tune this. Safe Git Data requests also retry network
  failures and HTTP 500/502/503/504 with exponential backoff;
  `MGIT_TRANSIENT_RETRIES` defaults to 3 (0 disables those retries).
  Large pushes save uploaded blobs and completed tree chunks in
  `.mgit-push.json`, so rerunning a failed push with the same changes
  resumes it. The file is mgit state: deleting it is safe but loses
  resume progress. Push checks for files over GitHub's 100 MB blob
  limit before making mutative requests. Large pushes print progress
  on stderr; this starts above 50 changed/added/deleted paths, above
  one tree request, or above 10 blob files. Small pushes stay quiet.
- Pushing to an empty repo bootstraps via a placeholder file
  (the Git Data API returns 409 on empty repos), deleted again in
  the same commit.
- No merge/rebase. Pull, re-apply, push.
- The original Python implementation lives in `legacy/mgit.py`;
  `.mgit.json` files are interchangeable between the two.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Security reports: [SECURITY.md](SECURITY.md).
Community standards: [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md).

## License

[MIT](LICENSE) © ZakoDevTeam
