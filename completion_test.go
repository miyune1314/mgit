package main

import (
	"strings"
	"testing"
)

func TestCompletionScripts(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		script, err := completionScript(shell)
		if err != nil {
			t.Fatalf("%s: %v", shell, err)
		}
		for _, want := range []string{"clone", "push", "whoami", "completion", "plugin"} {
			if !strings.Contains(script, want) {
				t.Errorf("%s completion missing %q", shell, want)
			}
		}
	}
	if _, err := completionScript("tcsh"); err == nil {
		t.Error("unknown shell should error")
	}
}

func TestCompletionCoversSubcommands(t *testing.T) {
	script, _ := completionScript("bash")
	for _, want := range []string{"view", "comment", "close", "reopen", "--reviewer", "--force"} {
		if !strings.Contains(script, want) {
			t.Errorf("bash completion missing %q", want)
		}
	}
	zsh, _ := completionScript("zsh")
	if !strings.HasPrefix(zsh, "#compdef mgit") {
		t.Error("zsh completion must start with #compdef")
	}
}

func TestSpecNamesUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range specNames() {
		if seen[name] {
			t.Errorf("duplicate command spec %q", name)
		}
		seen[name] = true
	}
}
