package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validValues() map[string][]byte {
	return map[string][]byte{
		"mode":    []byte("openai"),
		"baseUrl": []byte("https://api.deepseek.com/v1"),
		"api-key": []byte("sk-test-1234567890"),
		"model":   []byte("deepseek-v4"),
	}
}

func TestAddWritesFiveFilesInOrder(t *testing.T) {
	ids, _ := initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	tpl, _ := GetTemplate("llm")
	values := validValues()
	wantValues := map[string]string{
		"mode": "openai", "baseUrl": "https://api.deepseek.com/v1",
		"api-key": "sk-test-1234567890", "model": "deepseek-v4",
	}

	if err := Add(clientFor(f), tpl, "deepseek-v4", values); err != nil {
		t.Fatal(err)
	}
	puts, _ := f.snapshot()
	if len(puts) != 5 {
		t.Fatalf("puts = %d, want 5", len(puts))
	}
	want := []string{
		"deepseek-v4.mode.coffer",
		"deepseek-v4.baseUrl.coffer",
		"deepseek-v4.api-key.coffer",
		"deepseek-v4.model.coffer",
		"deepseek-v4.meta",
	}
	for i, p := range puts {
		if p.Path != want[i] {
			t.Fatalf("put %d = %s, want %s", i, p.Path, want[i])
		}
		if p.Branch != "main" {
			t.Fatalf("put %d branch = %s", i, p.Branch)
		}
	}
	// meta is the completion marker and must be plaintext JSON.
	m, err := ParseMeta(f.files["deepseek-v4.meta"], "deepseek-v4")
	if err != nil {
		t.Fatal(err)
	}
	if m.Template.ID != "llm" {
		t.Fatalf("template = %s", m.Template.ID)
	}
	// Every kv decrypts with the local private key and matches its path.
	for _, field := range tpl.Fields {
		env, err := DecryptValue(ids, f.files[Path("deepseek-v4", field.ID)], "deepseek-v4", field.ID)
		if err != nil {
			t.Fatal(err)
		}
		if env.Value != wantValues[field.ID] {
			t.Fatalf("%s: value = %q", field.ID, env.Value)
		}
		if env.Version != 1 {
			t.Fatalf("%s: version = %d", field.ID, env.Version)
		}
	}
	// Add wipes the caller's plaintext buffers.
	for k, v := range values {
		for _, b := range v {
			if b != 0 {
				t.Fatalf("%s: caller buffer not wiped", k)
			}
		}
	}
}

func TestAddRejectsExistingRemoteProfile(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	f.seed("deepseek-v4.meta", []byte(`{}`))
	t.Chdir(t.TempDir())
	err := Add(clientFor(f), Templates["llm"], "deepseek-v4", validValues())
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
	puts, _ := f.snapshot()
	if len(puts) != 0 {
		t.Fatal("must not write anything on conflict")
	}
}

func TestAddRejectsLocalDraft(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "deepseek-v4.meta"), []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	err := Add(clientFor(f), Templates["llm"], "deepseek-v4", validValues())
	if err == nil || !strings.Contains(err.Error(), "local draft") {
		t.Fatalf("err = %v", err)
	}
	if len(f.puts) != 0 {
		t.Fatal("must not write anything on conflict")
	}
}

func TestAddRejectsBadValues(t *testing.T) {
	initTestHome(t, "o/r")
	tpl := Templates["llm"]
	t.Chdir(t.TempDir())

	t.Run("missing field", func(t *testing.T) {
		f := newFakeGitHub(t)
		v := validValues()
		delete(v, "model")
		if err := Add(clientFor(f), tpl, "p", v); err == nil {
			t.Fatal("expected missing value error")
		}
	})
	t.Run("invalid enum", func(t *testing.T) {
		f := newFakeGitHub(t)
		v := validValues()
		v["mode"] = []byte("azure")
		if err := Add(clientFor(f), tpl, "p", v); err == nil {
			t.Fatal("expected validation error")
		}
		if len(f.puts) != 0 {
			t.Fatal("no file should be uploaded on validation failure")
		}
	})
	t.Run("invalid profile", func(t *testing.T) {
		f := newFakeGitHub(t)
		if err := Add(clientFor(f), tpl, "../evil", validValues()); err == nil {
			t.Fatal("expected profile error")
		}
	})
}

func TestAddRequiresIdentity(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	if err := Add(clientFor(f), Templates["llm"], "p", validValues()); err == nil {
		t.Fatal("expected identity error")
	}
}

func TestAddFailsLoudOnAPIError(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	f.status = 500
	if err := Add(clientFor(f), Templates["llm"], "p", validValues()); err == nil {
		t.Fatal("expected API error")
	}
}
