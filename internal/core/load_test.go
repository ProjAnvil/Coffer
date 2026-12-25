package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

const testCommit = "9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3"

func buildVault(t *testing.T, ids []age.Identity, rs []age.Recipient, profile string, values map[string]string, version int) *fileFetcher {
	t.Helper()
	tpl := Templates["llm"]
	meta, err := json.Marshal(NewMeta(tpl, profile))
	if err != nil {
		t.Fatal(err)
	}
	f := &fileFetcher{files: map[string][]byte{MetaPath(profile): meta}}
	for _, fld := range tpl.Fields {
		cipher, err := EncryptValue(rs, profile, fld.ID, []byte(values[fld.ID]), version)
		if err != nil {
			t.Fatal(err)
		}
		f.files[Path(profile, fld.ID)] = cipher
	}
	return f
}

func TestLoadDecryptsIntoMemory(t *testing.T) {
	ids, rs := initTestHome(t, "o/r")
	want := map[string]string{
		"mode": "openai", "baseUrl": "https://api.deepseek.com/v1",
		"api-key": "sk-test-1234567890", "model": "deepseek-v4",
	}
	f := buildVault(t, ids, rs, "deepseek-v4", want, 3)
	p := &ProjectConfig{Profile: "deepseek-v4", Repo: "o/r", Commit: testCommit}

	res, err := Load(f, ids, p, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Profile != "deepseek-v4" || res.Template != "llm" {
		t.Fatalf("result = %+v", res)
	}
	for k, v := range want {
		if res.Values[k] != v {
			t.Fatalf("%s = %q, want %q", k, res.Values[k], v)
		}
		if res.Versions[k] != 3 {
			t.Fatalf("%s version = %d", k, res.Versions[k])
		}
	}
	wantCalls := []string{
		"deepseek-v4.meta",
		"deepseek-v4.mode.coffer",
		"deepseek-v4.baseUrl.coffer",
		"deepseek-v4.api-key.coffer",
		"deepseek-v4.model.coffer",
	}
	if strings.Join(f.calls, ",") != strings.Join(wantCalls, ",") {
		t.Fatalf("fetch order = %v", f.calls)
	}
	summary, err := res.FieldSummary()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(summary), "sk-test") || strings.Contains(string(summary), "openai") {
		t.Fatalf("summary leaked values: %s", summary)
	}
	if !strings.Contains(string(summary), `"versions"`) {
		t.Fatalf("summary = %s", summary)
	}
}

func TestLoadRejectsVersionFloor(t *testing.T) {
	ids, rs := initTestHome(t, "o/r")
	f := buildVault(t, ids, rs, "p", validStringValues(), 1)
	p := &ProjectConfig{Profile: "p", Repo: "o/r", Commit: testCommit}
	if _, err := Load(f, ids, p, MinVersion{"api-key": 2}); err == nil {
		t.Fatal("expected floor error")
	}
	if _, err := Load(f, ids, p, MinVersion{"api-key": 1}); err != nil {
		t.Fatal(err)
	}
}

func validStringValues() map[string]string {
	return map[string]string{
		"mode": "openai", "baseUrl": "https://api.example.com/v1",
		"api-key": "sk-test-1234567890", "model": "m1",
	}
}

func TestLoadRejectsTamperedVault(t *testing.T) {
	ids, rs := initTestHome(t, "o/r")
	p := &ProjectConfig{Profile: "p", Repo: "o/r", Commit: testCommit}

	t.Run("missing meta", func(t *testing.T) {
		f := &fileFetcher{files: map[string][]byte{}}
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected meta fetch error")
		}
	})
	t.Run("bad meta", func(t *testing.T) {
		f := &fileFetcher{files: map[string][]byte{"p.meta": []byte("garbage")}}
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected meta parse error")
		}
	})
	t.Run("meta profile mismatch", func(t *testing.T) {
		b, _ := json.Marshal(NewMeta(Templates["llm"], "other"))
		f := &fileFetcher{files: map[string][]byte{"p.meta": b}}
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected profile mismatch")
		}
	})
	t.Run("meta fields tampered", func(t *testing.T) {
		m := NewMeta(Templates["llm"], "p")
		m.Template.Fields = []string{"mode", "baseUrl", "api-key", "evil"}
		b, _ := json.Marshal(m)
		f := &fileFetcher{files: map[string][]byte{"p.meta": b}}
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected template mismatch")
		}
	})
	t.Run("unknown template", func(t *testing.T) {
		m := NewMeta(Templates["llm"], "p")
		m.Template.ID = "unknown"
		b, _ := json.Marshal(m)
		f := &fileFetcher{files: map[string][]byte{"p.meta": b}}
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected unknown template")
		}
	})
	t.Run("ciphertext copied to wrong field", func(t *testing.T) {
		f := buildVault(t, ids, rs, "p", validStringValues(), 1)
		f.files["p.model.coffer"] = f.files["p.api-key.coffer"]
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected envelope mismatch")
		}
	})
	t.Run("corrupted ciphertext", func(t *testing.T) {
		f := buildVault(t, ids, rs, "p", validStringValues(), 1)
		b := f.files["p.api-key.coffer"]
		b[len(b)-10] ^= 0x01
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected decrypt failure")
		}
	})
	t.Run("missing field file", func(t *testing.T) {
		f := buildVault(t, ids, rs, "p", validStringValues(), 1)
		delete(f.files, "p.model.coffer")
		if _, err := Load(f, ids, p, nil); err == nil {
			t.Fatal("expected fetch error")
		}
	})
}

func TestLoadInputValidation(t *testing.T) {
	ids, _ := initTestHome(t, "o/r")
	f := &fileFetcher{files: map[string][]byte{}}
	if _, err := Load(f, ids, &ProjectConfig{Profile: "p", Repo: "o/r", Commit: "abc"}, nil); err == nil {
		t.Fatal("expected commit error")
	}
	if _, err := Load(nil, ids, &ProjectConfig{Profile: "p", Repo: "o/r", Commit: testCommit}, nil); err == nil {
		t.Fatal("expected nil fetcher error")
	}
	if _, err := Load(f, nil, &ProjectConfig{Profile: "p", Repo: "o/r", Commit: testCommit}, nil); err == nil {
		t.Fatal("expected no identities error")
	}
}

func TestProjectConfigValidate(t *testing.T) {
	good := &ProjectConfig{Profile: "deepseek-v4", Repo: "ProjAnvil/coffer-vault", Commit: testCommit}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*ProjectConfig{
		{Profile: "Bad", Repo: "o/r", Commit: testCommit},
		{Profile: "p", Repo: "o", Commit: testCommit},
		{Profile: "p", Repo: "o/r", Commit: "abc"},
		{Profile: "p", Repo: "o/r", Commit: strings.Repeat("z", 40)},
		{Profile: "p", Repo: "o/r", Branch: "bad..branch"},
		{Profile: "p", Repo: "o/r", Branch: "users/alice/"},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected error for %+v", bad)
		}
	}
	branch := &ProjectConfig{Profile: "p", Repo: "o/r", Branch: "users/alice"}
	if err := branch.Validate(); err != nil {
		t.Fatal(err)
	}
	if branch.Ref() != "users/alice" {
		t.Fatalf("ref = %q", branch.Ref())
	}
	if good.Ref() != testCommit {
		t.Fatalf("pin ref = %q", good.Ref())
	}
	if (&ProjectConfig{Profile: "p", Repo: "o/r"}).Ref() != DefaultBranch {
		t.Fatal("default ref mismatch")
	}
}

func TestReadProjectConfig(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "coffer.yaml")
	if err := os.WriteFile(p, []byte("profile: deepseek-v4\nrepo: ProjAnvil/coffer-vault\ncommit: "+testCommit+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadProjectConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Profile != "deepseek-v4" || cfg.Commit != testCommit {
		t.Fatalf("config = %+v", cfg)
	}
	if _, err := ReadProjectConfig(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected read error")
	}
	_ = os.WriteFile(p, []byte("repo: [\n"), 0600)
	if _, err := ReadProjectConfig(p); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestGitHubFetcher(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed("p.meta", []byte(`{"schema_version":1}`))
	c := clientFor(f)
	fetcher := &GitHubFetcher{Client: c, Ref: "users/alice"}
	b, err := fetcher.Fetch("p.meta")
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"schema_version":1}` {
		t.Fatalf("content = %q", b)
	}
	if _, err := fetcher.Fetch("missing.meta"); err != ErrNotFound {
		t.Fatalf("err = %v", err)
	}
}

func TestNewGitHubFetcherUsesConfig(t *testing.T) {
	f := &GitHubFetcher{Client: NewClient(&Config{Repo: "o/r", Branch: "main", Token: "t"}), Ref: testCommit}
	nf := NewGitHubFetcher(&Config{Repo: "o/r", Branch: "main", Token: "t"}, testCommit)
	if f.Ref != nf.Ref || f.Owner != nf.Owner {
		t.Fatal("fetcher mismatch")
	}
}
