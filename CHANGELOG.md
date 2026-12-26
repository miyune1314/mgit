# Changelog

## 0.9.0

- Split `main.go`/`commands.go` into focused files (api, meta, scan, remote, clone, status, branch, push, pull, log).
- Open-source project files: CONTRIBUTING, CODE_OF_CONDUCT, SECURITY, issue/PR templates.
- README badges; CI now checks gofmt and runs tests with `-race`.

## v0.8.0 — 2026-12-26

Agent-friendly release: structured output, config defaults, and a
bundled agent skill.

- `--json` on every command: exactly one JSON object on stdout,
  errors as `{"error": "..."}` on stderr with non-zero exit.
  `--no-json` overrides a config default. `status`, `diff`,
  `branch`, `log`, `pr/issue/repo list` and all mutating commands
  (clone/init/push/pull/create/pr/issue/release) report structured
  results — file lists, SHAs, numbers, URLs — instead of prose.
- Config file defaults: `$MGIT_CONFIG` or
  `~/.config/mgit/config.json` with `author_name`, `author_email`,
  `default_branch`, `json`, and `ignore_dirs` / `ignore_files` /
  `ignore_suffixes` extending the built-in ignores (mgit does not
  read `.gitignore`, so this is where generated output gets
  excluded). Env vars and flags still win. `mgit config` shows the
  effective configuration; see `config.example.json`.
- Agent skill: `skills/mgit/SKILL.md` documents commands, JSON
  shapes, config, and gotchas for coding agents driving mgit.

## v0.7.0 — 2026-12-26

- Incremental pull via the Compare API, full-tree fallback.

## v0.6.0 — 2026-12-26

- `release create` and `repo list` commands.

## v0.5.0 — 2026-12-26

- `issue list`, `pr create` alias with `--reviewer`, unit tests, CI.
