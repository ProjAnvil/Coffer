package coffer

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveConfigRefTable(t *testing.T) {
	commit := strings.Repeat("a", 40)
	cases := []struct {
		name    string
		opts    Options
		ref     string
		wantErr bool
	}{
		{"commit only", Options{Profile: "demo", Repo: "o/r", Commit: commit}, commit, false},
		{"branch only", Options{Profile: "demo", Repo: "o/r", Branch: "users/alice"}, "users/alice", false},
		{"commit wins", Options{Profile: "demo", Repo: "o/r", Commit: commit, Branch: "users/alice"}, commit, false},
		{"default main", Options{Profile: "demo", Repo: "o/r"}, "main", false},
		{"bad commit", Options{Profile: "demo", Repo: "o/r", Commit: "abc"}, "", true},
		{"bad commit hex", Options{Profile: "demo", Repo: "o/r", Commit: strings.Repeat("z", 40)}, "", true},
		{"bad branch dots", Options{Profile: "demo", Repo: "o/r", Branch: "bad..branch"}, "", true},
		{"bad branch slash", Options{Profile: "demo", Repo: "o/r", Branch: "users/"}, "", true},
		{"bad branch lock", Options{Profile: "demo", Repo: "o/r", Branch: "x.lock"}, "", true},
		{"missing profile", Options{Repo: "o/r", Branch: "main"}, "", true},
		{"missing repo", Options{Profile: "demo", Branch: "main"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := resolveConfig(tc.opts)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ref() != tc.ref {
				t.Fatalf("ref() = %q, want %q", cfg.ref(), tc.ref)
			}
		})
	}
}

func TestResolveConfigFromFileRefVariants(t *testing.T) {
	commit := strings.Repeat("b", 40)
	cases := []struct {
		name, yaml, ref string
	}{
		{"commit", "profile: demo\nrepo: o/r\ncommit: " + commit + "\n", commit},
		{"branch", "profile: demo\nrepo: o/r\nbranch: users/alice\n", "users/alice"},
		{"both", "profile: demo\nrepo: o/r\ncommit: " + commit + "\nbranch: users/alice\n", commit},
		{"neither", "profile: demo\nrepo: o/r\n", "main"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "coffer.yaml")
			if err := os.WriteFile(p, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := resolveConfig(Options{ConfigPath: p})
			if err != nil || cfg.ref() != tc.ref {
				t.Fatalf("ref = %q, %v; want %q", cfg.ref(), err, tc.ref)
			}
		})
	}
}

func TestGitHubFetcherEscapesBranchRef(t *testing.T) {
	var rawQuery, decodedRef string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/contents/") {
			rawQuery = r.URL.RawQuery
			decodedRef = r.URL.Query().Get("ref")
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": strings.Repeat("c", 40)})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": base64.StdEncoding.EncodeToString([]byte("{}")), "encoding": "base64",
		})
	}))
	defer srv.Close()
	f := NewGitHubFetcher("o/r", "users/alice", "t", srv.URL)
	if _, err := f.Fetch("demo.meta"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(rawQuery, "ref=users%2Falice") || decodedRef != "users/alice" {
		t.Fatalf("rawQuery = %q, decoded = %q", rawQuery, decodedRef)
	}
}

func TestEnvExpanderCrossProfileOnBranch(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: users/alice\n")

	var refs []string
	shaFor := func(name string) string {
		h := sha1.Sum([]byte(name))
		return hex.EncodeToString(h[:])
	}
	shaToBytes := map[string][]byte{}
	for name, b := range f.files {
		shaToBytes[shaFor(name)] = b
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/git/blobs/") {
			sha := strings.TrimPrefix(r.URL.Path, "/repos/o/r/git/blobs/")
			b, ok := shaToBytes[sha]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": base64.StdEncoding.EncodeToString(b), "encoding": "base64",
			})
			return
		}
		ref := r.URL.Query().Get("ref")
		refs = append(refs, ref)
		if ref != "users/alice" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/repos/o/r/contents/")
		if _, ok := f.files[name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sha": shaFor(name)})
	}))
	defer srv.Close()

	e := NewEnvExpander(dir, Options{Identity: ident, Token: "t", APIBase: srv.URL})
	got, err := e.Expand("${coffer:SECRET}-${coffer:shared.SUFFIX}")
	if err != nil {
		t.Fatal(err)
	}
	if got != "app-SECRET-value-shared-SUFFIX-value" {
		t.Fatalf("expand = %q", got)
	}
	if len(refs) != 6 {
		t.Fatalf("expected 6 contents calls (2 profiles x meta + 2 fields), got %d: %v", len(refs), refs)
	}
	for _, ref := range refs {
		if ref != "users/alice" {
			t.Fatalf("cross-profile used ref %q", ref)
		}
	}
}

func TestExpandUserVariablePrecedenceAndForms(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".config", "coffer"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(home, ".config", "coffer", "config.yaml"), "user: Alice.Smith\n")

	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})

	// Local config is used when COFFER_USER is empty.
	t.Setenv("COFFER_USER", "")
	if got, err := e.Expand("${coffer:@USER.SECRET}"); err != nil || got != "alice-smith-SECRET-value" {
		t.Fatalf("local config user = %q, %v", got, err)
	}

	// COFFER_USER overrides local config, with normalization and prefix form.
	t.Setenv("COFFER_USER", "Alice_Smith")
	if got, err := e.Expand("${coffer:deepseek-@USER.SECRET}"); err != nil || got != "deepseek-alice-smith-SECRET-value" {
		t.Fatalf("prefix form = %q, %v", got, err)
	}

	// Nested and foreign expressions are not touched.
	foreign := "${HOME}/x $HOME ${coffer:${USER}}"
	if got, err := e.Expand(foreign); err != nil || got != foreign {
		t.Fatalf("foreign = %q, %v; want %q", got, err, foreign)
	}

	// Invalid user and unknown variable fail loud.
	t.Setenv("COFFER_USER", "...")
	if _, err := e.Expand("${coffer:@USER.SECRET}"); err == nil {
		t.Fatal("expected invalid user error")
	}
	t.Setenv("COFFER_USER", "Alice_Smith")
	if _, err := e.Expand("${coffer:@TEAM.SECRET}"); err == nil {
		t.Fatal("expected unknown variable error")
	}

	// .env file mixes @USER, plain values, and foreign expressions.
	envPath := filepath.Join(dir, "mixed.env")
	content := "PLAIN=as-is\nUSER_KEY=${coffer:@USER.SECRET}\nFOREIGN=${HOME}/x\n"
	if err := os.WriteFile(envPath, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	kv, err := e.ResolveEnvFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if kv["PLAIN"] != "as-is" || kv["USER_KEY"] != "alice-smith-SECRET-value" || kv["FOREIGN"] != "${HOME}/x" {
		t.Fatalf("kv = %v", kv)
	}
}

func TestExpressionBoundaryForms(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n")
	t.Setenv("COFFER_USER", "alice-smith")
	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})

	// Unmatched and nested forms pass through untouched.
	for _, literal := range []string{
		"${coffer:}", "${coffer:", "${coffer:${USER}.SECRET}", "${coffer:app/@USER.SECRET}",
		"$HOME", "${HOME}/x",
	} {
		got, err := e.Expand(literal)
		if err != nil || got != literal {
			t.Fatalf("literal %q = %q, %v", literal, got, err)
		}
	}
	// Malformed keys fail loud.
	for _, bad := range []string{
		"${coffer:.SECRET}", "${coffer:app.}", "${coffer:app..SECRET}",
		"${coffer:app.SECRET.extra}",
		"${coffer:@USER}", "${coffer:@USER1.SECRET}", "${coffer:@user.SECRET}",
	} {
		if _, err := e.Expand(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
	// Duplicate expressions resolve from cache.
	got, err := e.Expand("${coffer:SECRET}|${coffer:SECRET}")
	if err != nil || got != "app-SECRET-value|app-SECRET-value" {
		t.Fatalf("duplicate = %q, %v", got, err)
	}
	// One-pass expansion: decrypted values containing ${...} are not re-expanded.
	e.loaded["app"] = &Result{Values: map[string]string{"INJECT": "${coffer:SECRET}-${HOME}"}}
	got, err = e.Expand("${coffer:INJECT}")
	if err != nil || got != "${coffer:SECRET}-${HOME}" {
		t.Fatalf("one-pass = %q, %v", got, err)
	}
}

func TestGitHubFetcherBoundaryErrors(t *testing.T) {
	cases := []struct {
		name, contents, blob string
		contentsStatus       int
	}{
		{"bad blob sha", `{"sha":"short"}`, "", http.StatusOK},
		{"bad blob encoding", `{"sha":"` + strings.Repeat("a", 40) + `"}`, `{"encoding":"utf8"}`, http.StatusOK},
		{"contents 404", ``, "", http.StatusNotFound},
		{"contents 500", ``, "", http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.contentsStatus != http.StatusOK {
					w.WriteHeader(tc.contentsStatus)
					return
				}
				if strings.Contains(r.URL.Path, "/contents/") {
					_, _ = w.Write([]byte(tc.contents))
					return
				}
				_, _ = w.Write([]byte(tc.blob))
			}))
			defer srv.Close()
			f := NewGitHubFetcher("o/r", "main", "t", srv.URL)
			if _, err := f.Fetch("app.meta"); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestLoadVersionFloorOnBranch(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: users/alice\n")
	opts := Options{ConfigPath: filepath.Join(dir, "coffer.yaml"), Identity: ident, Fetcher: f}
	if _, err := Load(opts); err != nil {
		t.Fatal(err)
	}
	opts.MinVersions = map[string]int{"SECRET": 1}
	if _, err := Load(opts); err != nil {
		t.Fatalf("floor == version: %v", err)
	}
	opts.MinVersions = map[string]int{"SECRET": 2}
	if _, err := Load(opts); err == nil {
		t.Fatal("expected floor error")
	}
}
