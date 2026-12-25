package coffer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

// The expression layer is a pure rewrite over the load layer: tests drive
// it with the same mapFetcher fixture pattern as coffer_test.go, plus one
// repo-style fixture carrying two profiles for the cross-profile form.

func twoProfileFixture(t *testing.T) (string, *mapFetcher) {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	f := &mapFetcher{files: map[string][]byte{}}
	for _, profile := range []string{"app", "shared", "alice-smith", "deepseek-alice-smith"} {
		metaBytes, _ := json.Marshal(map[string]any{
			"schema_version": 1, "profile": profile,
			"template": map[string]any{"id": "custom", "version": 1, "fields": []string{"SECRET", "SUFFIX"}},
			"version":  1,
		})
		f.files[profile+".meta"] = metaBytes
		for _, field := range []string{"SECRET", "SUFFIX"} {
			plain := profile + "-" + field + "-value"
			env, _ := json.Marshal(map[string]any{
				"profile": profile, "field": field, "value": plain,
				"version": 1, "updated_at": "2026-12-24T00:00:00Z",
			})
			out := &bytes.Buffer{}
			w, err := age.Encrypt(out, id.Recipient())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write(env); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			f.files[profile+"."+field+".coffer"] = out.Bytes()
		}
	}
	return id.String(), f
}

func writeYAML(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestExpandPinnedAndCrossProfile(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\ncommit: "+testCommit+"\n")
	f.files["coffer.yaml"] = nil // config read from disk, fetcher for vault

	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})
	// Config path is a real file; keep the fetcher for vault paths.
	got, err := e.Expand("pre-${coffer:SECRET}-mid-${coffer:shared.SUFFIX}-post")
	if err != nil {
		t.Fatal(err)
	}
	want := "pre-app-SECRET-value-mid-shared-SUFFIX-value-post"
	if got != want {
		t.Fatalf("expand = %q want %q", got, want)
	}
}

func TestExpandLeavesForeignExpressions(t *testing.T) {
	e := &EnvExpander{loaded: map[string]*Result{}}
	in := "${HOME}/x ${coffer:nope.FIELD}"
	// No fetcher and no config: the coffer expression must ERROR (loud),
	// while a foreign one would pass through if no coffer expr exists.
	if _, err := e.Expand(in); err == nil {
		t.Fatal("unresolvable coffer expression accepted")
	}
	// Pure foreign text passes through untouched (no loads attempted).
	out, err := e.Expand("${HOME}/x")
	if err != nil {
		t.Fatal(err)
	}
	if out != "${HOME}/x" {
		t.Fatalf("foreign expression rewritten: %q", out)
	}
}

func TestResolveEnvFileMixed(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\ncommit: "+testCommit+"\n")

	envPath := filepath.Join(dir, "test.env")
	content := "# comment\n\nPLAIN=as-is\nCOMPOSE=${coffer:SECRET}-${coffer:shared.SUFFIX}\nCROSS=${coffer:shared.SECRET}\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})
	kv, err := e.ResolveEnvFile(envPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(kv) != 3 {
		t.Fatalf("kv = %v", kv)
	}
	if kv["PLAIN"] != "as-is" {
		t.Fatalf("PLAIN = %q", kv["PLAIN"])
	}
	if !strings.HasPrefix(kv["COMPOSE"], "app-SECRET-value-") || !strings.HasSuffix(kv["COMPOSE"], "-shared-SUFFIX-value") {
		t.Fatalf("COMPOSE = %q", kv["COMPOSE"])
	}
	if kv["CROSS"] != "shared-SECRET-value" {
		t.Fatalf("CROSS = %q", kv["CROSS"])
	}
}

func TestExpandUserVariable(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\nbranch: main\n")

	t.Setenv("COFFER_USER", "Alice_Smith")
	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})
	got, err := e.Expand("${coffer:@USER.SECRET}")
	if err != nil {
		t.Fatal(err)
	}
	if got != "alice-smith-SECRET-value" {
		t.Fatalf("expand = %q", got)
	}
	if _, err := e.Expand("${coffer:@FOO.SECRET}"); err == nil {
		t.Fatal("expected unknown variable error")
	}
	if _, err := e.Expand("${coffer:app.@USER}"); err == nil {
		t.Fatal("expected invalid key error")
	}

	// COFFER_USER empty: local config user source.
	t.Setenv("COFFER_USER", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".config", "coffer"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeYAML(t, filepath.Join(home, ".config", "coffer", "config.yaml"), "user: alice.smith\n")
	e2 := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})
	if got, err := e2.Expand("${coffer:@USER.SECRET}"); err != nil || got != "alice-smith-SECRET-value" {
		t.Fatalf("local user expand = %q, %v", got, err)
	}
}

func TestResolveEnvFileMissingField(t *testing.T) {
	ident, f := twoProfileFixture(t)
	dir := t.TempDir()
	writeYAML(t, filepath.Join(dir, "coffer.yaml"), "profile: app\nrepo: o/r\ncommit: "+testCommit+"\n")
	envPath := filepath.Join(dir, "bad.env")
	_ = os.WriteFile(envPath, []byte("X=${coffer:NO_SUCH}\n"), 0o600)

	e := NewEnvExpander(dir, Options{Identity: ident, Fetcher: f, Token: "t"})
	if _, err := e.ResolveEnvFile(envPath); err == nil || !strings.Contains(err.Error(), "NO_SUCH") {
		t.Fatalf("missing field err = %v", err)
	}
}
