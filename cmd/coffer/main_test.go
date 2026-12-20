package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRootCommands(t *testing.T) {
	root := newRootCmd()
	want := map[string]bool{
		"init": false, "add": false, "set": false,
		"verify": false, "list": false, "search": false,
	}
	for _, c := range root.Commands() {
		if _, ok := want[c.Name()]; ok {
			want[c.Name()] = true
		}
	}
	for name, found := range want {
		if !found {
			t.Fatalf("missing command %s", name)
		}
	}
}

func TestUseTUI(t *testing.T) {
	t.Setenv("COFFER_NO_TUI", "")
	forceNoTUI = false
	if useTUI() {
		t.Fatal("test process must not be a TTY")
	}
	forceNoTUI = true
	if useTUI() {
		t.Fatal("--no-tui must force line mode")
	}
	forceNoTUI = false
	t.Setenv("COFFER_NO_TUI", "1")
	if useTUI() {
		t.Fatal("COFFER_NO_TUI must force line mode")
	}
}

func TestInitCommand(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	forceNoTUI = false
	root := newRootCmd()
	root.SetArgs([]string{"init", "--repo", "ProjAnvil/coffer-vault", "--branch", "main"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(home, ".config", "coffer")
	for _, name := range []string{"identity", "recipient", "config.yaml"} {
		if _, err := os.Stat(filepath.Join(d, name)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(d, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ProjAnvil/coffer-vault") {
		t.Fatalf("config = %q", b)
	}
	// Idempotent: running again must not replace the identity.
	before, _ := os.ReadFile(filepath.Join(d, "identity"))
	root2 := newRootCmd()
	root2.SetArgs([]string{"init", "--repo", "o/r"})
	if err := root2.Execute(); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(d, "identity"))
	if string(before) != string(after) {
		t.Fatal("identity overwritten")
	}
}

func TestReadLineSharedReader(t *testing.T) {
	old := lineReader
	t.Cleanup(func() { lineReader = old })
	lineReader = bufio.NewReader(strings.NewReader("openai\nhttps://api.example.com/v1\n"))
	a, err := readLine("mode")
	if err != nil {
		t.Fatal(err)
	}
	b, err := readLine("baseUrl")
	if err != nil {
		t.Fatal(err)
	}
	if a != "openai" || b != "https://api.example.com/v1" {
		t.Fatalf("a=%q b=%q", a, b)
	}
}

func TestRootLineModeHelp(t *testing.T) {
	t.Setenv("COFFER_NO_TUI", "1")
	root := newRootCmd()
	root.SetArgs([]string{})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
}
