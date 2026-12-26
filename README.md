# mgit

A tiny git-like CLI that talks to GitHub through the Git Data API.
No local `.git` directory, no `git` binary required — just Python 3
and an API token.

It exists to stop writing one-off push scripts every time something
needs to land in a repo.

## How it works

`clone` downloads the repo tree file by file and drops a `.mgit.json`
next to your working copy. That file remembers the base commit and the
blob SHA of every file. `status` diffs your files against those SHAs,
`push` uploads only what changed, builds a new tree and commit through
the API, and moves the branch ref. If the remote moved since your
base, push refuses and tells you to pull first — no merge machinery,
on purpose.

Commit author defaults can be overridden with `MGIT_AUTHOR_NAME` /
`MGIT_AUTHOR_EMAIL`.

## Usage

```bash
mgit clone OWNER/REPO [DIR] [--branch B]
mgit init  OWNER/REPO [DIR] [--branch B]   # attach an existing/empty dir
mgit status [DIR]                          # modified/added/deleted vs base
mgit push  [DIR] -m "message" [--branch B] # refuses if remote moved
mgit pull  [DIR] [--force]                 # refuses over local changes
mgit log   OWNER/REPO [--branch B] [-n N]
mgit create OWNER/REPO [--private|--public] [--description X]
mgit pr    OWNER/REPO --title T --head B [--base main] [--body-file F]
mgit issue OWNER/REPO --title T [--body-file F]
mgit api   METHOD PATH [JSON_FILE]         # raw passthrough, 204-safe
```

## Install

It's one file:

```bash
curl -O https://raw.githubusercontent.com/zakonet/mgit/main/mgit.py
chmod +x mgit.py
./mgit.py --help
```

Auth note: this copy is wired for an environment where the GitHub
token is injected by a credential surrogate — the token is never
read, printed, or stored by the tool itself. If you fork it, swap
the `call()` auth for your own token handling.

## Notes / limits

- Ignored locally: `.git/`, `node_modules/`, `__pycache__/`,
  `.wrangler/`, `.DS_Store`, `*.pyc`, and `.mgit.json` itself.
- Executable bit (`100755`) is preserved both ways.
- Large files download via the raw blob media type.
- Pushing to an empty repo bootstraps via a placeholder file
  (the Git Data API returns 409 on empty repos), deleted again in
  the same commit.
- No merge/rebase. Pull, re-apply, push.

## License

MIT © ZakoDevTeam
