// Package mgit implements the mgit CLI: a tiny git-like tool that
// talks to GitHub through the Git Data API, with no local .git
// directory and no git binary. cmd/mgit is the thin entry point.
//
// Layout: cli.go dispatches commands; clone/status/diff/branch/
// push/pull/log cover the working-copy flow against .mgit.json;
// pr/issue/release/repo/github_extra cover the GitHub surface;
// completion.go generates shell completion from the command
// registry; plugin.go dispatches unknown commands to external
// mgit-* executables, git-style.
package mgit
