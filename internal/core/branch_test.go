package core

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeUser(t *testing.T) {
	cases := map[string]string{
		"Alice_Smith": "alice-smith",
		"  Bob.42  ":  "bob-42",
		"UPPER":       "upper",
		"a--b":        "a-b",
	}
	for in, want := range cases {
		got, err := NormalizeUser(in)
		if err != nil || got != want {
			t.Fatalf("NormalizeUser(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "...", "-a-", strings.Repeat("a", 64)} {
		if _, err := NormalizeUser(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestValidateBranch(t *testing.T) {
	for _, good := range []string{"main", "users/alice", "dev-1.2"} {
		if err := ValidateBranch(good); err != nil {
			t.Fatalf("ValidateBranch(%q): %v", good, err)
		}
	}
	for _, bad := range []string{"", "-bad", "bad..branch", "users/", "a//b", "a@{b}", "x.lock", "x."} {
		if err := ValidateBranch(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestResolveUserPrecedence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_USER", "Env_User")
	if u, err := ResolveUser(); err != nil || u != "env-user" {
		t.Fatalf("env user = %q, %v", u, err)
	}
	t.Setenv("COFFER_USER", "")
	if err := SaveConfig(Config{Repo: "o/r", Branch: "main", User: "Config.User"}); err != nil {
		t.Fatal(err)
	}
	if u, err := ResolveUser(); err != nil || u != "config-user" {
		t.Fatalf("config user = %q, %v", u, err)
	}
}

func TestEnsureUserBranch(t *testing.T) {
	var created string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/users/alice":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/repos/o/r/git/ref/heads/main":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ref": "refs/heads/main", "object": map[string]string{"sha": "abc123"},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/o/r/git/refs":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			created = body["ref"] + "@" + body["sha"]
			_ = json.NewEncoder(w).Encode(map[string]any{"ref": body["ref"]})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c := &Client{Owner: "o", Repo: "r", Branch: "main", Token: "t", BaseURL: srv.URL, HTTP: http.DefaultClient}
	if err := EnsureUserBranch(c, "users/alice"); err != nil {
		t.Fatal(err)
	}
	if created != "refs/heads/users/alice@abc123" {
		t.Fatalf("created = %q", created)
	}
	if err := EnsureUserBranch(c, "bad..branch"); err == nil {
		t.Fatal("expected branch validation error")
	}
}

func TestInitWithUserUpdatesExistingConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COFFER_TOKEN", "test-token")
	if _, err := Init("o/r", "main", ""); err != nil {
		t.Fatal(err)
	}
	if rec, err := Init("o/r", "users/alice", "Alice_Smith"); err != nil || rec != "" {
		t.Fatalf("second init = %q, %v", rec, err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Branch != "users/alice" || cfg.User != "alice-smith" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestProjectConfigRefTable(t *testing.T) {
	commit := strings.Repeat("a", 40)
	cases := []struct {
		name    string
		cfg     ProjectConfig
		ref     string
		wantErr bool
	}{
		{"commit only", ProjectConfig{Profile: "p", Repo: "o/r", Commit: commit}, commit, false},
		{"branch only", ProjectConfig{Profile: "p", Repo: "o/r", Branch: "users/alice"}, "users/alice", false},
		{"commit wins", ProjectConfig{Profile: "p", Repo: "o/r", Commit: commit, Branch: "users/alice"}, commit, false},
		{"default main", ProjectConfig{Profile: "p", Repo: "o/r"}, "main", false},
		{"bad commit", ProjectConfig{Profile: "p", Repo: "o/r", Commit: "abc"}, "", true},
		{"bad branch", ProjectConfig{Profile: "p", Repo: "o/r", Branch: "bad..branch"}, "", true},
		{"missing profile", ProjectConfig{Repo: "o/r", Branch: "main"}, "", true},
		{"missing repo", ProjectConfig{Profile: "p", Branch: "main"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected validation error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := tc.cfg.Ref(); got != tc.ref {
				t.Fatalf("Ref() = %q, want %q", got, tc.ref)
			}
		})
	}
}

func TestReadProjectConfigRefVariants(t *testing.T) {
	commit := strings.Repeat("b", 40)
	cases := []struct {
		name, yaml, commit, branch, ref string
	}{
		{"commit", "profile: p\nrepo: o/r\ncommit: " + commit + "\n", commit, "", commit},
		{"branch", "profile: p\nrepo: o/r\nbranch: users/alice\n", "", "users/alice", "users/alice"},
		{"both", "profile: p\nrepo: o/r\ncommit: " + commit + "\nbranch: users/alice\n", commit, "users/alice", commit},
		{"neither", "profile: p\nrepo: o/r\n", "", "", "main"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "coffer.yaml")
			if err := os.WriteFile(p, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := ReadProjectConfig(p)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Commit != tc.commit || cfg.Branch != tc.branch || cfg.Ref() != tc.ref {
				t.Fatalf("config = %+v, ref = %q", cfg, cfg.Ref())
			}
		})
	}
}

func TestClientGetEscapesBranchRef(t *testing.T) {
	var gotRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotRef = r.URL.Query().Get("ref")
		_ = json.NewEncoder(w).Encode(FileResponse{
			Content: "e30=", Encoding: "base64", SHA: strings.Repeat("c", 40),
		})
	}))
	defer srv.Close()
	c := &Client{Owner: "o", Repo: "r", Token: "t", BaseURL: srv.URL, HTTP: http.DefaultClient}
	if _, err := c.Get("p.meta", "users/alice"); err != nil {
		t.Fatal(err)
	}
	if gotRef != "users/alice" {
		t.Fatalf("decoded ref = %q, want users/alice", gotRef)
	}
}

func TestEnsureUserBranchAlreadyExists(t *testing.T) {
	posts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts++
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ref": "refs/heads/users/alice", "object": map[string]string{"sha": "abc123"},
		})
	}))
	defer srv.Close()
	c := &Client{Owner: "o", Repo: "r", Branch: "main", Token: "t", BaseURL: srv.URL, HTTP: http.DefaultClient}
	if err := EnsureUserBranch(c, "users/alice"); err != nil {
		t.Fatal(err)
	}
	if posts != 0 {
		t.Fatalf("created branch when it already exists: %d POSTs", posts)
	}
}

func TestEnsureUserBranchErrors(t *testing.T) {
	t.Run("ref api error", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		c := &Client{Owner: "o", Repo: "r", Branch: "main", BaseURL: srv.URL, HTTP: http.DefaultClient}
		if err := EnsureUserBranch(c, "users/alice"); err == nil || !strings.Contains(err.Error(), "500") {
			t.Fatalf("expected API error, got %v", err)
		}
	})
	t.Run("missing base branch", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		c := &Client{Owner: "o", Repo: "r", Branch: "main", BaseURL: srv.URL, HTTP: http.DefaultClient}
		if err := EnsureUserBranch(c, "users/alice"); err != ErrNotFound {
			t.Fatalf("expected ErrNotFound, got %v", err)
		}
	})
}

func TestSaveConfigValidation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COFFER_TOKEN", "test-token")
	for _, bad := range []Config{
		{Repo: "bad", Branch: "main"},
		{Repo: "o/r", Branch: "bad..branch"},
		{Repo: "o/r", Branch: "main", User: "..."},
	} {
		if err := SaveConfig(bad); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
	if err := SaveConfig(Config{Repo: "o/r", Branch: "users/bob", User: "Bob"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Branch != "users/bob" || cfg.User != "bob" {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestResolveUserFromOSFallback(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_USER", "")
	u, err := ResolveUser()
	if err != nil || u == "" {
		t.Fatalf("OS user fallback = %q, %v", u, err)
	}
}

func TestBoundaryLengths(t *testing.T) {
	user63 := strings.Repeat("a", 63)
	user64 := strings.Repeat("a", 64)
	if got, err := NormalizeUser(user63); err != nil || got != user63 {
		t.Fatalf("63-char user = %q, %v", got, err)
	}
	if _, err := NormalizeUser(user64); err == nil {
		t.Fatal("expected 64-char user error")
	}
	branch200 := "u/" + strings.Repeat("a", 198)
	branch201 := "u/" + strings.Repeat("a", 199)
	if err := ValidateBranch(branch200); err != nil {
		t.Fatalf("200-char branch: %v", err)
	}
	if err := ValidateBranch(branch201); err == nil {
		t.Fatal("expected 201-char branch error")
	}
	for _, bad := range []string{"\u5f20\u4e09", "alice\u5f20\u4e09", "a-", "-a", "a_", "_a"} {
		if _, err := NormalizeUser(bad); err == nil {
			t.Fatalf("expected user error for %q", bad)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"  a__b..c  ", "a-b-c"},
		{"a..b", "a-b"},
	} {
		if got, err := NormalizeUser(tc.in); err != nil || got != tc.want {
			t.Fatalf("separator collapse %q = %q, %v; want %q", tc.in, got, err, tc.want)
		}
	}
}

func TestCommitRejectsUppercase(t *testing.T) {
	upper := strings.ToUpper(strings.Repeat("a", 40))
	p := &ProjectConfig{Profile: "p", Repo: "o/r", Commit: upper}
	if err := p.Validate(); err == nil {
		t.Fatal("expected uppercase commit error")
	}
}

func TestResolveUserWhitespaceOnlyFallsBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_USER", "   ")
	if err := SaveConfig(Config{Repo: "o/r", Branch: "main", User: "Fallback.User"}); err != nil {
		t.Fatal(err)
	}
	if u, err := ResolveUser(); err != nil || u != "fallback-user" {
		t.Fatalf("whitespace user fallback = %q, %v", u, err)
	}
}

func TestCreateRefError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := &Client{Owner: "o", Repo: "r", BaseURL: srv.URL, HTTP: http.DefaultClient}
	if err := c.CreateRef("users/alice", "abc123"); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("expected API error, got %v", err)
	}
}
