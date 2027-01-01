package mgit

import (
	"fmt"
	"sort"
	"strings"
)

// commandSpec is the single source of truth for shell completion:
// top-level commands, their subcommands, and the flags each accepts.
// Keep it in sync with the dispatch in cli.go (a test checks that
// every spec name is a real command by construction of this list).
type commandSpec struct {
	name string
	desc string
	subs []subSpec
	// flags for commands without subcommands
	flags []string
}

type subSpec struct {
	name  string
	desc  string
	flags []string
}

var globalFlags = []string{"--json", "--no-json", "--help"}

var commandSpecs = []commandSpec{
	{name: "clone", desc: "clone a repo via the Git Data API", flags: []string{"--branch"}},
	{name: "init", desc: "attach an existing/empty dir to a repo", flags: []string{"--branch"}},
	{name: "status", desc: "modified/added/deleted vs base"},
	{name: "diff", desc: "unified diff vs base commit"},
	{name: "branch", desc: "list remote branches"},
	{name: "push", desc: "push local changes", flags: []string{"-m", "--message", "--branch"}},
	{name: "pull", desc: "pull remote changes", flags: []string{"--force"}},
	{name: "log", desc: "recent commits", flags: []string{"--branch", "-n"}},
	{name: "create", desc: "create a repository", flags: []string{"--private", "--public", "--description"}},
	{name: "whoami", desc: "show the authenticated GitHub user"},
	{name: "pr", desc: "pull requests", subs: []subSpec{
		{name: "create", desc: "open a pull request", flags: []string{"--title", "--head", "--base", "--body", "--body-file", "--reviewer"}},
		{name: "list", desc: "list pull requests", flags: []string{"--state"}},
		{name: "view", desc: "show one pull request"},
		{name: "comment", desc: "comment on a pull request", flags: []string{"--body", "--body-file"}},
		{name: "review", desc: "request reviewers", flags: []string{"--reviewer"}},
		{name: "merge", desc: "merge a pull request", flags: []string{"--squash", "--rebase"}},
		{name: "close", desc: "close a pull request"},
	}},
	{name: "issue", desc: "issues", subs: []subSpec{
		{name: "create", desc: "open an issue", flags: []string{"--title", "--body", "--body-file"}},
		{name: "list", desc: "list issues", flags: []string{"--state"}},
		{name: "view", desc: "show one issue"},
		{name: "comment", desc: "comment on an issue", flags: []string{"--body", "--body-file"}},
		{name: "close", desc: "close an issue"},
		{name: "reopen", desc: "reopen an issue"},
	}},
	{name: "release", desc: "releases", subs: []subSpec{
		{name: "create", desc: "create a release", flags: []string{"--name", "--notes", "--notes-file", "--prerelease", "--draft"}},
		{name: "list", desc: "list releases", flags: []string{"--limit"}},
	}},
	{name: "repo", desc: "repositories", subs: []subSpec{
		{name: "list", desc: "list an owner's repositories", flags: []string{"--limit"}},
		{name: "view", desc: "show one repository"},
	}},
	{name: "actions", desc: "GitHub Actions", subs: []subSpec{
		{name: "list", desc: "recent workflow runs", flags: []string{"--limit", "--branch", "--status"}},
	}},
	{name: "tag", desc: "tags", subs: []subSpec{
		{name: "list", desc: "list tags", flags: []string{"--limit"}},
	}},
	{name: "plugin", desc: "external mgit-* subcommands", subs: []subSpec{
		{name: "list", desc: "list discovered plugins"},
	}},
	{name: "completion", desc: "generate shell completion", flags: []string{}},
	{name: "api", desc: "raw GitHub API passthrough"},
	{name: "config", desc: "show effective config"},
	{name: "version", desc: "print version"},
	{name: "help", desc: "print usage"},
}

func specNames() []string {
	names := make([]string, 0, len(commandSpecs))
	for _, c := range commandSpecs {
		names = append(names, c.name)
	}
	return names
}

func findSpec(name string) *commandSpec {
	for i := range commandSpecs {
		if commandSpecs[i].name == name {
			return &commandSpecs[i]
		}
	}
	return nil
}

// completionScript renders a completion script for shell
// (bash|zsh|fish|powershell). Scripts are static word lists baked
// from commandSpecs — no callback into mgit at completion time, so
// they work offline and never leak a token.
func completionScript(shell string) (string, error) {
	switch shell {
	case "bash":
		return bashCompletion(), nil
	case "zsh":
		return zshCompletion(), nil
	case "fish":
		return fishCompletion(), nil
	case "powershell":
		return powershellCompletion(), nil
	default:
		return "", fmt.Errorf("unknown shell %q (want bash|zsh|fish|powershell)", shell)
	}
}

func allFlags(c *commandSpec, sub *subSpec) []string {
	flags := append([]string{}, globalFlags...)
	if sub != nil {
		flags = append(flags, sub.flags...)
	} else {
		flags = append(flags, c.flags...)
	}
	sort.Strings(flags)
	return flags
}

func bashCompletion() string {
	var b strings.Builder
	b.WriteString("# mgit bash completion. Install: mgit completion bash > ~/.local/share/bash-completion/completions/mgit\n")
	b.WriteString("_mgit() {\n  local cur prev words cword\n  _init_completion || return\n")
	fmt.Fprintf(&b, "  local commands=%q\n", strings.Join(specNames(), " "))
	b.WriteString("  if [ \"$cword\" -eq 1 ]; then\n    COMPREPLY=( $(compgen -W \"$commands\" -- \"$cur\") )\n    return\n  fi\n")
	b.WriteString("  case \"${words[1]}\" in\n")
	for _, c := range commandSpecs {
		if len(c.subs) == 0 {
			continue
		}
		var subs []string
		for _, s := range c.subs {
			subs = append(subs, s.name)
		}
		fmt.Fprintf(&b, "    %s)\n      if [ \"$cword\" -eq 2 ]; then COMPREPLY=( $(compgen -W %q -- \"$cur\") ); return; fi\n",
			c.name, strings.Join(subs, " "))
		b.WriteString("      case \"${words[2]}\" in\n")
		for i := range c.subs {
			fmt.Fprintf(&b, "        %s) COMPREPLY=( $(compgen -W %q -- \"$cur\") ) ;;\n",
				c.subs[i].name, strings.Join(allFlags(&c, &c.subs[i]), " "))
		}
		b.WriteString("      esac ;;\n")
	}
	b.WriteString("  esac\n")
	// Flag fallback for plain commands.
	b.WriteString("  if [ ${#COMPREPLY[@]} -eq 0 ]; then\n    case \"${words[1]}\" in\n")
	for i := range commandSpecs {
		c := &commandSpecs[i]
		if len(c.subs) > 0 {
			continue
		}
		fmt.Fprintf(&b, "      %s) COMPREPLY=( $(compgen -W %q -- \"$cur\") ) ;;\n",
			c.name, strings.Join(allFlags(c, nil), " "))
	}
	b.WriteString("    esac\n  fi\n}\ncomplete -F _mgit mgit\n")
	return b.String()
}

func zshCompletion() string {
	var b strings.Builder
	b.WriteString("#compdef mgit\n# mgit zsh completion. Install: mgit completion zsh > \"${fpath[1]}/_mgit\"\n")
	b.WriteString("_mgit() {\n  local -a commands\n  commands=(\n")
	for _, c := range commandSpecs {
		fmt.Fprintf(&b, "    %q\n", c.name+":"+c.desc)
	}
	b.WriteString("  )\n  if (( CURRENT == 2 )); then\n    _describe 'command' commands\n    return\n  fi\n")
	b.WriteString("  case ${words[2]} in\n")
	for _, c := range commandSpecs {
		if len(c.subs) == 0 {
			continue
		}
		fmt.Fprintf(&b, "    %s)\n      if (( CURRENT == 3 )); then\n        local -a subs\n        subs=(\n", c.name)
		for _, s := range c.subs {
			fmt.Fprintf(&b, "          %q\n", s.name+":"+s.desc)
		}
		b.WriteString("        )\n        _describe 'subcommand' subs\n      else\n")
		b.WriteString("        case ${words[3]} in\n")
		for i := range c.subs {
			fmt.Fprintf(&b, "          %s) _arguments %s ;;\n", c.subs[i].name, zshFlagArgs(allFlags(&c, &c.subs[i])))
		}
		b.WriteString("        esac\n      fi\n      ;;\n")
	}
	for i := range commandSpecs {
		c := &commandSpecs[i]
		if len(c.subs) > 0 {
			continue
		}
		fmt.Fprintf(&b, "    %s) _arguments %s ;;\n", c.name, zshFlagArgs(allFlags(c, nil)))
	}
	b.WriteString("  esac\n}\n_mgit \"$@\"\n")
	return b.String()
}

func zshFlagArgs(flags []string) string {
	var parts []string
	for _, f := range flags {
		parts = append(parts, fmt.Sprintf("%q", f))
	}
	return strings.Join(parts, " ")
}

func fishCompletion() string {
	var b strings.Builder
	b.WriteString("# mgit fish completion. Install: mgit completion fish > ~/.config/fish/completions/mgit.fish\n")
	b.WriteString("complete -c mgit -f\n")
	for _, c := range commandSpecs {
		fmt.Fprintf(&b, "complete -c mgit -n '__fish_use_subcommand' -a %s -d %q\n", c.name, c.desc)
		for _, s := range c.subs {
			fmt.Fprintf(&b, "complete -c mgit -n '__fish_seen_subcommand_from %s' -a %s -d %q\n", c.name, s.name, s.desc)
		}
	}
	for i := range commandSpecs {
		c := &commandSpecs[i]
		if len(c.subs) == 0 {
			for _, f := range allFlags(c, nil) {
				fmt.Fprintf(&b, "complete -c mgit -n '__fish_seen_subcommand_from %s' -l %s\n",
					c.name, strings.TrimLeft(f, "-"))
			}
			continue
		}
		for j := range c.subs {
			for _, f := range allFlags(c, &c.subs[j]) {
				fmt.Fprintf(&b, "complete -c mgit -n '__fish_seen_subcommand_from %s %s' -l %s\n",
					c.name, c.subs[j].name, strings.TrimLeft(f, "-"))
			}
		}
	}
	return b.String()
}

func powershellCompletion() string {
	var b strings.Builder
	b.WriteString("# mgit PowerShell completion. Install: mgit completion powershell | Out-String | Invoke-Expression\n")
	b.WriteString("Register-ArgumentCompleter -CommandName mgit -ScriptBlock {\n")
	b.WriteString("  param($wordToComplete, $commandAst, $cursorPosition)\n")
	b.WriteString("  $words = $commandAst.CommandElements | ForEach-Object { $_.Extent.Text }\n")
	fmt.Fprintf(&b, "  $commands = @(%s)\n", psList(specNames()))
	b.WriteString("  $candidates = @()\n")
	b.WriteString("  if ($words.Count -le 2) { $candidates = $commands }\n")
	for _, c := range commandSpecs {
		if len(c.subs) == 0 {
			continue
		}
		var subs []string
		for _, s := range c.subs {
			subs = append(subs, s.name)
		}
		fmt.Fprintf(&b, "  elseif ($words[1] -eq %q -and $words.Count -le 3) { $candidates = @(%s) }\n",
			c.name, psList(subs))
	}
	b.WriteString("  else { $candidates = @('--json','--no-json','--help') }\n")
	b.WriteString("  $candidates | Where-Object { $_ -like \"$wordToComplete*\" } | ForEach-Object {\n")
	b.WriteString("    [System.Management.Automation.CompletionResult]::new($_, $_, 'ParameterValue', $_)\n  }\n}\n")
	return b.String()
}

func psList(items []string) string {
	var parts []string
	for _, it := range items {
		parts = append(parts, fmt.Sprintf("'%s'", strings.ReplaceAll(it, "'", "''")))
	}
	return strings.Join(parts, ",")
}

func cmdCompletion(shell string) {
	if shell == "" {
		fatal("completion needs a shell: bash|zsh|fish|powershell")
	}
	script, err := completionScript(shell)
	if err != nil {
		fatal("%v", err)
	}
	if emit(map[string]any{"shell": shell, "script": script}) {
		return
	}
	fmt.Fprint(stdout, script)
}
