package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Plugin groundwork, git-style: an unknown command `mgit foo ...`
// runs an executable named `mgit-foo` found in the plugin dir
// ($MGIT_PLUGIN_DIR or ~/.config/mgit/plugins) or on $PATH. No
// shell is involved; args pass through verbatim and the plugin's
// exit code becomes mgit's. Plugins get MGIT_VERSION and
// MGIT_PLUGIN=1 in their environment so they can detect the host.
//
// Security notes: only files literally named mgit-<command> are
// considered, the command name is restricted to [a-z0-9-], and
// built-in commands always win — a plugin can never shadow one.

func pluginDir() string {
	if d := os.Getenv("MGIT_PLUGIN_DIR"); d != "" {
		return d
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "mgit", "plugins")
}

// validPluginName reports whether name is safe to turn into an
// mgit-<name> lookup: lowercase letters, digits, dashes; no dots,
// slashes, or leading dash (no path tricks, no flag confusion).
func validPluginName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		case r == '-' && i > 0:
		default:
			return false
		}
	}
	return true
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

// findPlugin locates mgit-<name>: plugin dir first, then $PATH.
func findPlugin(name string) (string, bool) {
	if !validPluginName(name) {
		return "", false
	}
	exe := "mgit-" + name
	if dir := pluginDir(); dir != "" {
		candidate := filepath.Join(dir, exe)
		if isExecutable(candidate) {
			return candidate, true
		}
	}
	path, err := exec.LookPath(exe)
	if err != nil {
		return "", false
	}
	return path, true
}

type pluginInfo struct {
	Name string
	Path string
}

// listPlugins discovers mgit-* executables in the plugin dir and
// on $PATH (plugin dir wins on name clashes, built-ins excluded).
func listPlugins() []pluginInfo {
	seen := map[string]bool{}
	var out []pluginInfo
	add := func(path string) {
		base := filepath.Base(path)
		name := strings.TrimPrefix(base, "mgit-")
		if name == base || !validPluginName(name) || seen[name] {
			return
		}
		if findSpec(name) != nil {
			return // built-in wins, never listed as plugin
		}
		seen[name] = true
		out = append(out, pluginInfo{Name: name, Path: path})
	}
	if dir := pluginDir(); dir != "" {
		if entries, err := os.ReadDir(dir); err == nil {
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), "mgit-") && isExecutable(filepath.Join(dir, e.Name())) {
					add(filepath.Join(dir, e.Name()))
				}
			}
		}
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "mgit-") && isExecutable(filepath.Join(dir, e.Name())) {
				add(filepath.Join(dir, e.Name()))
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func cmdPluginList() {
	plugins := listPlugins()
	if jsonOut {
		list := []map[string]any{}
		for _, p := range plugins {
			list = append(list, map[string]any{"name": p.Name, "path": p.Path})
		}
		emit(map[string]any{"plugin_dir": pluginDir(), "plugins": list})
		return
	}
	if len(plugins) == 0 {
		fmt.Printf("no plugins found (drop mgit-<name> executables in %s or on PATH)\n", pluginDir())
		return
	}
	for _, p := range plugins {
		fmt.Printf("%-20s %s\n", p.Name, p.Path)
	}
}

// runPlugin execs the plugin for name with rest as arguments and
// exits with its exit code. Returns false when no plugin exists.
func runPlugin(name string, rest []string) bool {
	path, ok := findPlugin(name)
	if !ok {
		return false
	}
	cmd := exec.Command(path, rest...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = append(os.Environ(),
		"MGIT_VERSION="+version,
		"MGIT_PLUGIN=1",
	)
	if jsonOut {
		cmd.Env = append(cmd.Env, "MGIT_JSON=1")
	}
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			os.Exit(exitErr.ExitCode())
		}
		fatal("plugin %s: %v", name, err)
	}
	return true
}
