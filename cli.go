package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

const usage = `mgit - a tiny git-like CLI backed by the GitHub Git Data API.

Auth: $MGIT_TOKEN or $GITHUB_TOKEN as a Bearer token; otherwise a
stored GitHub PAT via Muse's credential surrogate, when running
inside Muse. No local .git directory: clone/pull/push work
against a .mgit.json metadata file recording the base commit and
the blob SHA of every file.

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
  mgit pr list   OWNER/REPO [--state open|closed|all]
  mgit pr review OWNER/REPO#N --reviewer USER [--reviewer USER2]
  mgit pr merge  OWNER/REPO#N [--squash|--rebase]
  mgit issue OWNER/REPO --title T [--body-file F]
  mgit api   METHOD PATH [JSON_FILE]
  mgit --version
`

// args is a tiny flag parser: positional args and --flag value /
// --flag=value / boolean flags may be interleaved, like argparse.
type args struct {
	pos   []string
	flags map[string]string
	bools map[string]bool
}

func parseArgs(argv []string, valueFlags, boolFlags []string) *args {
	a := &args{flags: map[string]string{}, bools: map[string]bool{}}
	isValue := map[string]bool{}
	for _, f := range valueFlags {
		isValue[f] = true
	}
	isBool := map[string]bool{}
	for _, f := range boolFlags {
		isBool[f] = true
	}
	for i := 0; i < len(argv); i++ {
		tok := argv[i]
		if tok == "--" {
			a.pos = append(a.pos, argv[i+1:]...)
			break
		}
		if strings.HasPrefix(tok, "-") && tok != "-" {
			name := strings.TrimLeft(tok, "-")
			value := ""
			hasValue := false
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				value = name[eq+1:]
				name = name[:eq]
				hasValue = true
			}
			switch {
			case isBool[name]:
				a.bools[name] = true
			case isValue[name]:
				if !hasValue {
					i++
					if i >= len(argv) {
						fatal("flag --%s needs a value", name)
					}
					value = argv[i]
				}
				a.flags[name] = value
			default:
				fatal("unknown flag: %s", tok)
			}
			continue
		}
		a.pos = append(a.pos, tok)
	}
	return a
}

func (a *args) posOr(i int, fallback string) string {
	if i < len(a.pos) {
		return a.pos[i]
	}
	return fallback
}

func (a *args) requirePos(i int, what string) string {
	if i >= len(a.pos) {
		fmt.Fprint(os.Stderr, usage)
		fatal("missing %s", what)
	}
	return a.pos[i]
}

func main() {
	argv := os.Args[1:]
	if len(argv) == 0 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	switch argv[0] {
	case "--version", "-version", "version":
		fmt.Printf("mgit %s\n", version)
		return
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	}
	cmd, rest := argv[0], argv[1:]
	switch cmd {
	case "clone":
		a := parseArgs(rest, []string{"branch"}, nil)
		cmdClone(a.requirePos(0, "OWNER/REPO"), a.posOr(1, ""), a.flags["branch"])
	case "init":
		a := parseArgs(rest, []string{"branch"}, nil)
		cmdInit(a.requirePos(0, "OWNER/REPO"), a.posOr(1, ""), a.flags["branch"])
	case "status":
		a := parseArgs(rest, nil, nil)
		cmdStatus(a.posOr(0, ""))
	case "diff":
		a := parseArgs(rest, nil, nil)
		cmdDiff(a.posOr(0, ""))
	case "branch":
		a := parseArgs(rest, nil, nil)
		cmdBranch(a.posOr(0, ""))
	case "push":
		a := parseArgs(rest, []string{"m", "message", "branch"}, nil)
		msg := a.flags["message"]
		if msg == "" {
			msg = a.flags["m"]
		}
		if msg == "" {
			fatal("push needs -m \"message\"")
		}
		cmdPush(a.posOr(0, ""), msg, a.flags["branch"])
	case "pull":
		a := parseArgs(rest, nil, []string{"force"})
		cmdPull(a.posOr(0, ""), a.bools["force"])
	case "log":
		a := parseArgs(rest, []string{"branch", "n"}, nil)
		n := 10
		if v := a.flags["n"]; v != "" {
			parsed, err := strconv.Atoi(v)
			if err != nil {
				fatal("invalid -n value: %s", v)
			}
			n = parsed
		}
		cmdLog(a.requirePos(0, "OWNER/REPO"), a.flags["branch"], n)
	case "create":
		a := parseArgs(rest, []string{"description"}, []string{"private", "public"})
		cmdCreate(a.requirePos(0, "OWNER/REPO"), a.bools["public"], a.flags["description"])
	case "pr":
		if len(rest) > 0 {
			switch rest[0] {
			case "list":
				a := parseArgs(rest[1:], []string{"state"}, nil)
				cmdPRList(a.requirePos(0, "OWNER/REPO"), a.flags["state"])
				return
			case "review":
				var reviewers []string
				var kept []string
				for i := 1; i < len(rest); i++ {
					if rest[i] == "--reviewer" && i+1 < len(rest) {
						reviewers = append(reviewers, strings.Split(rest[i+1], ",")...)
						i++
					} else if strings.HasPrefix(rest[i], "--reviewer=") {
						reviewers = append(reviewers, strings.Split(strings.TrimPrefix(rest[i], "--reviewer="), ",")...)
					} else {
						kept = append(kept, rest[i])
					}
				}
				a := parseArgs(kept, nil, nil)
				cmdPRReview(a.requirePos(0, "OWNER/REPO#N"), reviewers)
				return
			case "merge":
				a := parseArgs(rest[1:], nil, []string{"squash", "rebase"})
				method := "merge"
				if a.bools["squash"] {
					method = "squash"
				} else if a.bools["rebase"] {
					method = "rebase"
				}
				cmdPRMerge(a.requirePos(0, "OWNER/REPO#N"), method)
				return
			}
		}
		a := parseArgs(rest, []string{"title", "head", "base", "body-file"}, nil)
		if a.flags["title"] == "" || a.flags["head"] == "" {
			fatal("pr needs --title T --head B")
		}
		base := a.flags["base"]
		if base == "" {
			base = "main"
		}
		cmdPR(a.requirePos(0, "OWNER/REPO"), a.flags["title"], a.flags["head"], base, a.flags["body-file"])
	case "issue":
		a := parseArgs(rest, []string{"title", "body-file"}, nil)
		if a.flags["title"] == "" {
			fatal("issue needs --title T")
		}
		cmdIssue(a.requirePos(0, "OWNER/REPO"), a.flags["title"], a.flags["body-file"])
	case "api":
		a := parseArgs(rest, nil, nil)
		cmdAPI(a.requirePos(0, "METHOD"), a.requirePos(1, "PATH"), a.posOr(2, ""))
	default:
		fmt.Fprint(os.Stderr, usage)
		fatal("unknown command: %s", cmd)
	}
}
