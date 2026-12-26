# Security Policy

## Supported versions

Only the latest release is supported.

## Reporting a vulnerability

Please do **not** open a public issue for security problems. Email the
maintainer (see README) with details and reproduction steps. We aim to
acknowledge within a few days.

## Token safety

mgit reads `$MGIT_TOKEN` / `$GITHUB_TOKEN` and sends it only to
`api.github.com` as a Bearer token. Never paste tokens into issues, PRs,
or logs. If you leak one, revoke it immediately in GitHub settings.
