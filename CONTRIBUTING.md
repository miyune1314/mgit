# Contributing to mgit

Thanks for helping! mgit is a small, stdlib-only Go CLI — keep it that way.

## Development

```bash
go vet ./...
go test ./...
go build -o mgit ./cmd/mgit
```

- Go 1.24+, no third-party dependencies (please don't add any without discussion).
- Layout: `cmd/mgit` is the thin entry point, all logic lives in
  `internal/mgit`. One command or concern per file there
  (`push.go`, `pr.go`, `api.go`, ...); no `.go` files in the repo root.
- Every command supports `--json`; new commands must too, with errors on stderr.
- Add tests for parsing/logic changes. Network code stays behind `call`/`callMap`.
- Run `gofmt -w cmd internal` before committing. CI checks formatting, vet, tests, and cross-compiles.

## Pull requests

- Conventional Commits (`feat:`, `fix:`, `docs:`, `refactor:`).
- Describe what changed and how you tested it.
- Keep PRs focused; unrelated cleanups go in separate PRs.

## Reporting bugs

Use the issue templates. Include `mgit` version, OS/arch, the command you ran
(redact tokens!), and expected vs actual output.
