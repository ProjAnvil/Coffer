package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ProjAnvil/coffer/internal/core"
)

func TestInitPersonalBranch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_TOKEN", "test-token")
	t.Setenv("COFFER_USER", "")
	t.Setenv("COFFER_NO_TUI", "1")

	var created string
	branchExists := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/users/alice-smith":
			if branchExists {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"ref": "refs/heads/users/alice-smith", "object": map[string]string{"sha": "deadbeef"},
				})
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/main":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ref": "refs/heads/main", "object": map[string]string{"sha": "deadbeef"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			created = body["ref"]
			branchExists = true
			_ = json.NewEncoder(w).Encode(map[string]any{"ref": body["ref"]})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("COFFER_API_BASE", srv.URL)

	root := newRootCmd()
	root.SetArgs([]string{"init", "--repo", "o/r", "--personal-branch", "--user", "Alice_Smith"})
	root.SetOut(os.Stdout)
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if created != "refs/heads/users/alice-smith" {
		t.Fatalf("created = %q", created)
	}
	cfg, err := core.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Branch != "users/alice-smith" || cfg.User != "alice-smith" {
		t.Fatalf("config = %+v", cfg)
	}
	if _, err := os.Stat(filepath.Join(home, ".config", "coffer", "identity")); err != nil {
		t.Fatal(err)
	}

	// Second run must keep identity and still succeed (idempotent).
	created = ""
	root2 := newRootCmd()
	root2.SetArgs([]string{"init", "--repo", "o/r", "--personal-branch", "--user", "Alice_Smith"})
	if err := root2.Execute(); err != nil {
		t.Fatal(err)
	}
	if created != "" {
		t.Fatalf("branch recreated on second init: %q", created)
	}
}

func TestInitRejectsBadUser(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, user := range []string{"...", "\u5f20\u4e09", "-alice", "alice-", strings.Repeat("a", 64)} {
		root := newRootCmd()
		root.SetArgs([]string{"init", "--repo", "o/r", "--personal-branch", "--user", user})
		root.SetOut(os.Stdout)
		if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "invalid --user") {
			t.Fatalf("user %q: expected invalid --user error, got %v", user, err)
		}
	}
}

func TestInitRejectsBadBranchAndRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"init", "--repo", "bad", "--branch", "main"},
		{"init", "--repo", "o/r", "--branch", "bad..branch"},
		{"init", "--repo", "o/r", "--branch", "u/" + strings.Repeat("a", 199)},
	} {
		root := newRootCmd()
		root.SetArgs(args)
		root.SetOut(os.Stdout)
		if err := root.Execute(); err == nil {
			t.Fatalf("%v: expected error", args)
		}
	}
}

func TestInitPersonalBranchRequiresToken(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COFFER_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	root := newRootCmd()
	root.SetArgs([]string{"init", "--repo", "o/r", "--personal-branch", "--user", "alice"})
	root.SetOut(os.Stdout)
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "missing token") {
		t.Fatalf("expected missing token error, got %v", err)
	}
}

func TestInitBranchUpdatesExistingIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_TOKEN", "test-token")
	t.Setenv("COFFER_NO_TUI", "1")
	run := func(args ...string) error {
		root := newRootCmd()
		root.SetArgs(args)
		root.SetOut(os.Stdout)
		return root.Execute()
	}
	if err := run("init", "--repo", "o/r"); err != nil {
		t.Fatal(err)
	}
	identity, err := os.ReadFile(filepath.Join(home, ".config", "coffer", "identity"))
	if err != nil {
		t.Fatal(err)
	}
	if err := run("init", "--repo", "o/r", "--branch", "users/bob"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(home, ".config", "coffer", "identity"))
	if err != nil {
		t.Fatal(err)
	}
	if string(identity) != string(after) {
		t.Fatal("identity was overwritten")
	}
	cfg, err := core.LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Branch != "users/bob" {
		t.Fatalf("branch = %q", cfg.Branch)
	}
}

func TestVerifyWithBranchConfig(t *testing.T) {
	v := newVaultServer(t)
	v.rejectRef = strings.Repeat("a", 40)
	home := t.TempDir()
	work := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_TOKEN", "test-token")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("COFFER_NO_TUI", "1")
	t.Setenv("COFFER_API_KEY", "sk-branch-key-1234567890")
	t.Chdir(work)

	run := func(args ...string) error {
		root := newRootCmd()
		root.SetArgs(args)
		root.SetOut(os.Stdout)
		return root.Execute()
	}
	if err := run("init", "--repo", "o/r", "--branch", "users/alice"); err != nil {
		t.Fatal(err)
	}
	old := lineReader
	t.Cleanup(func() { lineReader = old })
	lineReader = bufio.NewReader(strings.NewReader("deepseek-v4\nopenai\nhttps://api.deepseek.com/v1\ndeepseek-v4\n"))
	if err := run("add", "--template", "llm"); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(work, "coffer.yaml")
	cases := []struct {
		name, yaml string
		wantErr    bool
	}{
		{"branch", "profile: deepseek-v4\nrepo: o/r\nbranch: users/alice\n", false},
		{"default main", "profile: deepseek-v4\nrepo: o/r\n", false},
		{"quoted branch", "profile: deepseek-v4\nrepo: o/r\nbranch: \"users/alice\"\n", false},
		{"invalid branch", "profile: deepseek-v4\nrepo: o/r\nbranch: bad..branch\n", true},
		{"branch too long", "profile: deepseek-v4\nrepo: o/r\nbranch: u/" + strings.Repeat("a", 199) + "\n", true},
		{"uppercase commit", "profile: deepseek-v4\nrepo: o/r\ncommit: " + strings.ToUpper(v.rejectRef) + "\n", true},
		{"commit wins over branch", "profile: deepseek-v4\nrepo: o/r\ncommit: " + v.rejectRef + "\nbranch: users/alice\n", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(cfgPath, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			err := run("verify", "--config", cfgPath)
			if tc.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tc.wantErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}
