package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/coffer/internal/core"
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

func TestPagerRows(t *testing.T) {
	entries := []core.RemoteEntry{
		{Name: "deepseek-v4.api-key.coffer", Size: 4},
		{Name: "deepseek-v4.meta", Size: 2},
		{Name: "README.md", Size: 1},
	}
	rows := pagerRows(entries)
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	if rows[0].Profile != "deepseek-v4" || rows[0].Field != "api-key" || rows[0].Kind != "kv" {
		t.Fatalf("row 0 = %+v", rows[0])
	}
	if rows[1].Kind != "meta" || rows[1].Size != 2 {
		t.Fatalf("row 1 = %+v", rows[1])
	}
	if rows[2].Kind != "other" || rows[2].Profile != "" {
		t.Fatalf("row 2 = %+v", rows[2])
	}
}
