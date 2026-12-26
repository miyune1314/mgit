#!/usr/bin/env python3
"""mgit - a tiny git-like CLI backed by the GitHub Git Data API.

Auth, in order:
  1. $MGIT_TOKEN or $GITHUB_TOKEN, sent as a Bearer token.
  2. Otherwise, the stored GitHub PAT (custom.github-pat) through Muse's
     surrogate credential mechanism, when running inside Muse. In that
     mode the token itself is never read, printed, or stored here.

No local .git directory: clone/pull/push work against a `.mgit.json`
metadata file that records the base commit and the blob SHA of every file.

Commands:
  mgit clone OWNER/REPO [DIR] [--branch B]
  mgit init  OWNER/REPO [DIR] [--branch B]     # attach an existing/empty dir
  mgit status [DIR]
  mgit diff  [DIR]                             # unified diff vs base commit
  mgit branch [DIR|OWNER/REPO]                 # list remote branches
  mgit push  [DIR] -m "message" [--branch B]   # default: branch in .mgit.json
  mgit pull  [DIR] [--force]
  mgit log   OWNER/REPO [--branch B] [-n N]
  mgit create OWNER/REPO [--private|--public] [--description X]
  mgit pr    OWNER/REPO --title T --head B [--base main] [--body-file F]
  mgit issue OWNER/REPO --title T [--body-file F]
  mgit api   METHOD PATH [JSON_FILE]
"""
import argparse
import base64
import difflib
import hashlib
import json
import os
import sys
import urllib.error
import urllib.request

__version__ = "0.2.0"

try:
    sys.path.insert(0, "/opt/muse/skills/custom-connector-setup/bin")
    from dynamic_credentials import add_surrogate_to_request  # noqa: E402
except Exception:  # outside Muse: env-token auth only
    add_surrogate_to_request = None


def env_token():
    """Token from the environment, or None to fall back to the surrogate."""
    return os.environ.get("MGIT_TOKEN") or os.environ.get("GITHUB_TOKEN") or None

META = ".mgit.json"
AUTHOR_NAME = os.environ.get("MGIT_AUTHOR_NAME", "Miyune")
AUTHOR_EMAIL = os.environ.get("MGIT_AUTHOR_EMAIL", "miyune@zako.net.cn")
IGNORE_DIRS = {".git", "node_modules", "__pycache__", ".wrangler"}
IGNORE_FILES = {META, ".DS_Store"}
IGNORE_SUFFIXES = (".pyc",)


class ApiError(Exception):
    def __init__(self, status, message, body=None):
        super().__init__(f"HTTP {status}: {message}")
        self.status = status
        self.body = body or {}


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise RuntimeError("redirect refused, verify the endpoint")


def call(method, path, payload=None, accept="application/vnd.github+json", raw=False):
    """One GitHub API call. Returns (status, parsed_json_or_bytes_or_None).

    Handles 204/empty bodies gracefully (returns None instead of crashing).
    """
    if not path.startswith("/"):
        path = "/" + path
    data = json.dumps(payload).encode() if payload is not None else None
    headers = {
        "Accept": accept,
        "X-GitHub-Api-Version": "2022-11-28",
        "Content-Type": "application/json",
        "User-Agent": "muse-mgit",
    }
    token = env_token()
    if token:
        headers["Authorization"] = f"Bearer {token}"
    request = urllib.request.Request(
        f"https://api.github.com{path}",
        data=data,
        method=method,
        headers=headers,
    )
    if not token:
        if add_surrogate_to_request is None:
            raise SystemExit(
                "no credentials: set MGIT_TOKEN or GITHUB_TOKEN "
                "(surrogate auth is only available inside Muse)")
        add_surrogate_to_request(request, "custom.github-pat",
                                 allowed_hosts=["api.github.com"])
    try:
        with urllib.request.build_opener(NoRedirect()).open(request, timeout=60) as resp:
            body = resp.read()
            status = resp.status
    except urllib.error.HTTPError as e:
        body = e.read()
        try:
            parsed = json.loads(body.decode()) if body else {}
        except Exception:
            parsed = {}
        raise ApiError(e.code, parsed.get("message", e.reason), parsed)
    if raw:
        return status, body
    if not body:
        return status, None
    return status, json.loads(body.decode())


# ---------------------------------------------------------------- helpers

def split_repo(spec):
    parts = spec.strip("/").split("/")
    if len(parts) != 2 or not all(parts):
        raise SystemExit(f"expected OWNER/REPO, got: {spec!r}")
    return parts[0], parts[1]


def blob_sha(content: bytes) -> str:
    return hashlib.sha1(b"blob %d\0" % len(content) + content).hexdigest()


def meta_path(d):
    return os.path.join(d, META)


def load_meta(d):
    p = meta_path(d)
    if not os.path.exists(p):
        raise SystemExit(f"no {META} in {d} - clone or init first")
    with open(p, encoding="utf-8") as f:
        return json.load(f)


def save_meta(d, meta):
    with open(meta_path(d), "w", encoding="utf-8") as f:
        json.dump(meta, f, indent=2, ensure_ascii=False, sort_keys=True)
        f.write("\n")


def scan_local(d):
    """Return {relpath: (sha, mode)} for all non-ignored local files."""
    out = {}
    for root, dirs, files in os.walk(d):
        dirs[:] = [x for x in dirs if x not in IGNORE_DIRS]
        for name in files:
            if name in IGNORE_FILES or name.endswith(IGNORE_SUFFIXES):
                continue
            full = os.path.join(root, name)
            rel = os.path.relpath(full, d).replace(os.sep, "/")
            with open(full, "rb") as f:
                content = f.read()
            mode = "100755" if os.access(full, os.X_OK) else "100644"
            out[rel] = (blob_sha(content), mode)
    return out


def diff_local(d, meta):
    """Return (modified, added, deleted) path lists vs metadata."""
    local = scan_local(d)
    base = meta.get("files", {})
    modified = sorted(p for p in base if p in local and local[p][0] != base[p])
    added = sorted(p for p in local if p not in base)
    deleted = sorted(p for p in base if p not in local)
    return modified, added, deleted, local


def default_branch(owner, repo):
    _, body = call("GET", f"/repos/{owner}/{repo}")
    return body["default_branch"]


def branch_head(owner, repo, branch):
    """Commit SHA of branch, or None if the branch/repo is empty."""
    try:
        _, body = call("GET", f"/repos/{owner}/{repo}/git/ref/heads/{branch}")
        return body["object"]["sha"]
    except ApiError as e:
        if e.status in (404, 409):
            return None
        raise


def fetch_tree(owner, repo, ref):
    """Return {path: (sha, mode)} for all blobs at ref, handling truncation."""
    _, body = call("GET", f"/repos/{owner}/{repo}/git/trees/{ref}?recursive=1")
    if not body.get("truncated"):
        return {
            e["path"]: (e["sha"], e.get("mode", "100644"))
            for e in body["tree"]
            if e["type"] == "blob"
        }
    # Truncated: walk subtrees breadth-first.
    out = {}
    queue = [("", ref)]
    while queue:
        prefix, sha = queue.pop(0)
        _, body = call("GET", f"/repos/{owner}/{repo}/git/trees/{sha}")
        for e in body["tree"]:
            path = f"{prefix}{e['path']}"
            if e["type"] == "tree":
                queue.append((path + "/", e["sha"]))
            elif e["type"] == "blob":
                out[path] = (e["sha"], e.get("mode", "100644"))
    return out


def download_blob(owner, repo, sha):
    _, body = call(
        "GET",
        f"/repos/{owner}/{repo}/git/blobs/{sha}",
        accept="application/vnd.github.raw+json",
        raw=True,
    )
    return body


def write_file(d, rel, content, mode="100644"):
    full = os.path.join(d, rel)
    os.makedirs(os.path.dirname(full) or d, exist_ok=True)
    with open(full, "wb") as f:
        f.write(content)
    if mode == "100755":
        os.chmod(full, 0o755)


# ---------------------------------------------------------------- commands

def cmd_clone(args):
    owner, repo = split_repo(args.repo)
    branch = args.branch or default_branch(owner, repo)
    head = branch_head(owner, repo, branch)
    if head is None:
        raise SystemExit(f"{owner}/{repo} branch {branch!r} is empty - use `mgit init` + push")
    d = args.dir or repo
    if os.path.exists(d) and os.listdir(d):
        raise SystemExit(f"target directory {d} exists and is not empty")
    os.makedirs(d, exist_ok=True)
    tree = fetch_tree(owner, repo, head)
    for path, (sha, mode) in sorted(tree.items()):
        write_file(d, path, download_blob(owner, repo, sha), mode)
    save_meta(d, {
        "owner": owner, "repo": repo, "branch": branch,
        "base_sha": head,
        "files": {p: sha for p, (sha, _) in tree.items()},
    })
    print(f"cloned {owner}/{repo}@{branch} ({head[:7]}) -> {d}  [{len(tree)} files]")


def cmd_init(args):
    owner, repo = split_repo(args.repo)
    branch = args.branch or "main"
    d = args.dir or "."
    os.makedirs(d, exist_ok=True)
    if os.path.exists(meta_path(d)):
        raise SystemExit(f"{meta_path(d)} already exists")
    head = branch_head(owner, repo, branch)
    files = {}
    if head:
        files = {p: sha for p, (sha, _) in fetch_tree(owner, repo, head).items()}
    save_meta(d, {"owner": owner, "repo": repo, "branch": branch,
                  "base_sha": head, "files": files})
    print(f"initialized {d} for {owner}/{repo}@{branch} (base: {head[:7] if head else 'empty'})")


def cmd_status(args):
    d = args.dir or "."
    meta = load_meta(d)
    modified, added, deleted, _ = diff_local(d, meta)
    print(f"{meta['owner']}/{meta['repo']}@{meta['branch']} "
          f"base {(meta.get('base_sha') or 'empty')[:7]}")
    if not (modified or added or deleted):
        print("clean")
        return
    for p in modified:
        print(f"  modified: {p}")
    for p in added:
        print(f"  added:    {p}")
    for p in deleted:
        print(f"  deleted:  {p}")


def _is_binary(content: bytes) -> bool:
    return b"\0" in content[:8192]


def cmd_diff(args):
    d = args.dir or "."
    meta = load_meta(d)
    owner, repo = meta["owner"], meta["repo"]
    modified, added, deleted, _ = diff_local(d, meta)
    if not (modified or added or deleted):
        print("no changes")
        return
    base = meta.get("files", {})
    for path in modified:
        with open(os.path.join(d, path), "rb") as f:
            local_content = f.read()
        base_content = download_blob(owner, repo, base[path])
        if _is_binary(local_content) or _is_binary(base_content):
            print(f"Binary file a/{path} and b/{path} differ")
            continue
        try:
            base_text = base_content.decode("utf-8")
            local_text = local_content.decode("utf-8")
        except UnicodeDecodeError:
            print(f"Binary file a/{path} and b/{path} differ")
            continue
        diff = difflib.unified_diff(
            base_text.splitlines(keepends=True),
            local_text.splitlines(keepends=True),
            fromfile=f"a/{path}", tofile=f"b/{path}",
        )
        sys.stdout.writelines(
            line if line.endswith("\n") else line + "\n\\ No newline at end of file\n"
            for line in diff)
    for path in added:
        print(f"added:   {path}")
    for path in deleted:
        print(f"deleted: {path}")
    print(f"{len(modified)} modified, {len(added)} added, {len(deleted)} deleted")


def cmd_branch(args):
    target = args.target
    current = None
    if target and not os.path.exists(meta_path(target)) and "/" in target:
        owner, repo = split_repo(target)
    else:
        meta = load_meta(target or ".")
        owner, repo, current = meta["owner"], meta["repo"], meta["branch"]
    branches = []
    page = 1
    while True:
        _, body = call("GET",
                       f"/repos/{owner}/{repo}/branches?per_page=100&page={page}")
        branches.extend(body)
        if len(body) < 100:
            break
        page += 1
    if not branches:
        print(f"{owner}/{repo} has no branches yet")
        return
    for b in branches:
        mark = "*" if b["name"] == current else " "
        print(f"{mark} {b['name']}  {b['commit']['sha'][:7]}")


def cmd_push(args):
    d = args.dir or "."
    meta = load_meta(d)
    owner, repo = meta["owner"], meta["repo"]
    branch = args.branch or meta["branch"]
    modified, added, deleted, local = diff_local(d, meta)
    if not (modified or added or deleted):
        print("nothing to push (no changes)")
        return
    head = branch_head(owner, repo, branch)
    if head is not None and head != meta.get("base_sha"):
        raise SystemExit(
            f"remote moved: {branch} is at {head[:7]}, "
            f"your base is {(meta.get('base_sha') or 'empty')[:7]} - "
            f"clone/pull that branch first")
    tree_entries = []
    ref_exists = head is not None
    if head is None and meta.get("base_sha"):
        # New branch in a non-empty repo: parent the commit on our base
        # and create the ref below instead of bootstrapping.
        head = meta["base_sha"]
    if head is None:
        # Git Data API refuses blob/tree creation on an empty repo (409).
        # Bootstrap with a placeholder file via the Contents API, then
        # delete it again in the real commit below.
        _, body = call("PUT", f"/repos/{owner}/{repo}/contents/.mgit-placeholder", {
            "message": "mgit: bootstrap empty repo",
            "content": base64.b64encode(b"init\n").decode(),
            "branch": branch,
            "author": {"name": AUTHOR_NAME, "email": AUTHOR_EMAIL},
            "committer": {"name": AUTHOR_NAME, "email": AUTHOR_EMAIL},
        })
        head = body["commit"]["sha"]
        ref_exists = True
        if ".mgit-placeholder" not in local:
            tree_entries.append({"path": ".mgit-placeholder", "mode": "100644",
                                 "type": "blob", "sha": None})
    for path in modified + added:
        with open(os.path.join(d, path), "rb") as f:
            content = f.read()
        _, body = call("POST", f"/repos/{owner}/{repo}/git/blobs", {
            "content": base64.b64encode(content).decode(), "encoding": "base64",
        })
        tree_entries.append({"path": path, "mode": local[path][1],
                             "type": "blob", "sha": body["sha"]})
    for path in deleted:
        tree_entries.append({"path": path, "mode": "100644",
                             "type": "blob", "sha": None})
    tree_payload = {"tree": tree_entries}
    if head:
        _, commit = call("GET", f"/repos/{owner}/{repo}/git/commits/{head}")
        tree_payload["base_tree"] = commit["tree"]["sha"]
    _, tree = call("POST", f"/repos/{owner}/{repo}/git/trees", tree_payload)
    _, commit = call("POST", f"/repos/{owner}/{repo}/git/commits", {
        "message": args.message,
        "tree": tree["sha"],
        "parents": [head] if head else [],
        "author": {"name": AUTHOR_NAME, "email": AUTHOR_EMAIL},
        "committer": {"name": AUTHOR_NAME, "email": AUTHOR_EMAIL},
    })
    if ref_exists:
        call("PATCH", f"/repos/{owner}/{repo}/git/refs/heads/{branch}",
             {"sha": commit["sha"], "force": False})
    else:
        call("POST", f"/repos/{owner}/{repo}/git/refs",
             {"ref": f"refs/heads/{branch}", "sha": commit["sha"]})
    meta["branch"] = branch
    meta["base_sha"] = commit["sha"]
    meta["files"] = {p: sha for p, (sha, _) in local.items()}
    save_meta(d, meta)
    print(f"pushed {commit['sha'][:7]} to {owner}/{repo}@{branch}: {args.message}")
    print(f"  {len(modified)} modified, {len(added)} added, {len(deleted)} deleted")


def cmd_pull(args):
    d = args.dir or "."
    meta = load_meta(d)
    owner, repo, branch = meta["owner"], meta["repo"], meta["branch"]
    modified, added, deleted, _ = diff_local(d, meta)
    if (modified or added or deleted) and not args.force:
        raise SystemExit("local changes present - push first or pull --force to overwrite")
    head = branch_head(owner, repo, branch)
    if head is None:
        raise SystemExit(f"remote branch {branch!r} is empty")
    if head == meta.get("base_sha") and not args.force:
        print("already up to date")
        return
    tree = fetch_tree(owner, repo, head)
    base = meta.get("files", {})
    changed = [p for p, (sha, _) in tree.items() if base.get(p) != sha]
    removed = [p for p in base if p not in tree]
    for path in changed:
        sha, mode = tree[path]
        write_file(d, path, download_blob(owner, repo, sha), mode)
    for path in removed:
        full = os.path.join(d, path)
        if os.path.exists(full):
            os.remove(full)
    meta["base_sha"] = head
    meta["files"] = {p: sha for p, (sha, _) in tree.items()}
    save_meta(d, meta)
    print(f"pulled {owner}/{repo}@{branch} -> {head[:7]} "
          f"[{len(changed)} updated, {len(removed)} removed]")


def cmd_log(args):
    owner, repo = split_repo(args.repo)
    path = f"/repos/{owner}/{repo}/commits?per_page={args.n}"
    if args.branch:
        path += f"&sha={args.branch}"
    _, body = call("GET", path)
    for c in body:
        msg = c["commit"]["message"].splitlines()[0]
        print(f"{c['sha'][:7]}  {c['commit']['author']['date'][:10]}  "
              f"{c['commit']['author']['name']}  {msg}")


def cmd_create(args):
    owner, repo = split_repo(args.repo)
    _, me = call("GET", "/user")
    endpoint = "/user/repos" if owner == me["login"] else f"/orgs/{owner}/repos"
    payload = {"name": repo, "private": not args.public, "auto_init": False}
    if args.description:
        payload["description"] = args.description
    _, body = call("POST", endpoint, payload)
    print(f"created {body['full_name']} ({'private' if body['private'] else 'public'}): "
          f"{body['html_url']}")


def read_body(args):
    if getattr(args, "body_file", None):
        with open(args.body_file, encoding="utf-8") as f:
            return f.read()
    return ""


def cmd_pr(args):
    owner, repo = split_repo(args.repo)
    _, body = call("POST", f"/repos/{owner}/{repo}/pulls", {
        "title": args.title, "head": args.head,
        "base": args.base, "body": read_body(args),
    })
    print(f"PR #{body['number']}: {body['html_url']}")


def cmd_issue(args):
    owner, repo = split_repo(args.repo)
    _, body = call("POST", f"/repos/{owner}/{repo}/issues",
                   {"title": args.title, "body": read_body(args)})
    print(f"issue #{body['number']}: {body['html_url']}")


def cmd_api(args):
    payload = None
    if args.json_file:
        with open(args.json_file, encoding="utf-8") as f:
            payload = json.load(f)
    status, body = call(args.method.upper(), args.path, payload)
    print(json.dumps({"status": status, "body": body}, ensure_ascii=False))


def main():
    p = argparse.ArgumentParser(prog="mgit", description=__doc__,
                                formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--version", action="version",
                   version=f"mgit {__version__}")
    sub = p.add_subparsers(dest="cmd", required=True)

    s = sub.add_parser("clone", help="clone a repo (no .git, uses .mgit.json)")
    s.add_argument("repo"); s.add_argument("dir", nargs="?")
    s.add_argument("--branch"); s.set_defaults(fn=cmd_clone)

    s = sub.add_parser("init", help="attach a local dir to a repo")
    s.add_argument("repo"); s.add_argument("dir", nargs="?")
    s.add_argument("--branch"); s.set_defaults(fn=cmd_init)

    s = sub.add_parser("status", help="show local changes vs base")
    s.add_argument("dir", nargs="?"); s.set_defaults(fn=cmd_status)

    s = sub.add_parser("diff", help="unified diff of local changes vs base")
    s.add_argument("dir", nargs="?"); s.set_defaults(fn=cmd_diff)

    s = sub.add_parser("branch", help="list remote branches (* = current)")
    s.add_argument("target", nargs="?", help="checkout dir or OWNER/REPO")
    s.set_defaults(fn=cmd_branch)

    s = sub.add_parser("push", help="commit local changes and push")
    s.add_argument("dir", nargs="?")
    s.add_argument("-m", "--message", required=True)
    s.add_argument("--branch"); s.set_defaults(fn=cmd_push)

    s = sub.add_parser("pull", help="update local files from remote")
    s.add_argument("dir", nargs="?")
    s.add_argument("--force", action="store_true"); s.set_defaults(fn=cmd_pull)

    s = sub.add_parser("log", help="recent commits")
    s.add_argument("repo"); s.add_argument("--branch")
    s.add_argument("-n", type=int, default=10); s.set_defaults(fn=cmd_log)

    s = sub.add_parser("create", help="create a repo (org or user)")
    s.add_argument("repo")
    s.add_argument("--private", action="store_true", help="(default)")
    s.add_argument("--public", action="store_true")
    s.add_argument("--description"); s.set_defaults(fn=cmd_create)

    s = sub.add_parser("pr", help="open a pull request")
    s.add_argument("repo"); s.add_argument("--title", required=True)
    s.add_argument("--head", required=True); s.add_argument("--base", default="main")
    s.add_argument("--body-file"); s.set_defaults(fn=cmd_pr)

    s = sub.add_parser("issue", help="open an issue")
    s.add_argument("repo"); s.add_argument("--title", required=True)
    s.add_argument("--body-file"); s.set_defaults(fn=cmd_issue)

    s = sub.add_parser("api", help="raw GitHub API passthrough")
    s.add_argument("method"); s.add_argument("path")
    s.add_argument("json_file", nargs="?"); s.set_defaults(fn=cmd_api)

    args = p.parse_args()
    try:
        args.fn(args)
    except ApiError as e:
        print(json.dumps({"status": e.status, "error": str(e),
                          "errors": e.body.get("errors")}, ensure_ascii=False),
              file=sys.stderr)
        raise SystemExit(1)


if __name__ == "__main__":
    main()
