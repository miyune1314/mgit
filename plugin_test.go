package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidPluginName(t *testing.T) {
	for _, ok := range []string{"hello", "my-tool", "a1", "x"} {
		if !validPluginName(ok) {
			t.Errorf("%q should be valid", ok)
		}
	}
	for _, bad := range []string{"", "-x", "../evil", "a/b", "a.b", "UPPER", "a b", "a_b"} {
		if validPluginName(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestFindAndListPlugins(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MGIT_PLUGIN_DIR", dir)
	t.Setenv("PATH", dir) // isolate from host PATH plugins
	write := func(name string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("mgit-hello", 0o755)
	write("mgit-notexec", 0o644)
	write("mgit-push", 0o755) // built-in shadow attempt
	write("other", 0o755)

	path, ok := findPlugin("hello")
	if !ok || filepath.Base(path) != "mgit-hello" {
		t.Fatalf("findPlugin(hello) = %q, %v", path, ok)
	}
	if _, ok := findPlugin("notexec"); ok {
		t.Error("non-executable should not be a plugin")
	}
	if _, ok := findPlugin("../hello"); ok {
		t.Error("path trick should not resolve")
	}

	plugins := listPlugins()
	if len(plugins) != 1 || plugins[0].Name != "hello" {
		t.Fatalf("listPlugins = %+v, want only hello (built-in push excluded)", plugins)
	}
}
