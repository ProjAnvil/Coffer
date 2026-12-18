package core

import (
	"strings"
	"testing"
)

func TestSetRotatesOneField(t *testing.T) {
	ids, _ := initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	tpl := Templates["llm"]
	if err := Add(clientFor(f), tpl, "deepseek-v4", validValues()); err != nil {
		t.Fatal(err)
	}
	before, _ := f.snapshot()
	if len(before) != 5 {
		t.Fatalf("setup puts = %d", len(before))
	}
	oldSHA := f.blobSHA(f.files["deepseek-v4.api-key.coffer"])

	if err := Set(clientFor(f), tpl, "deepseek-v4", "api-key", []byte("sk-rotated-9876543210")); err != nil {
		t.Fatal(err)
	}
	puts, _ := f.snapshot()
	if len(puts) != 6 {
		t.Fatalf("puts = %d, want 6", len(puts))
	}
	last := puts[5]
	if last.Path != "deepseek-v4.api-key.coffer" || last.SHA != oldSHA {
		t.Fatalf("last put = %+v, want sha %s", last, oldSHA)
	}
	if !strings.Contains(last.Message, "rotate") {
		t.Fatalf("message = %s", last.Message)
	}
	env, err := DecryptValue(ids, f.files["deepseek-v4.api-key.coffer"], "deepseek-v4", "api-key")
	if err != nil {
		t.Fatal(err)
	}
	if env.Value != "sk-rotated-9876543210" || env.Version != 2 {
		t.Fatalf("envelope = %+v", env)
	}
	// Other files and meta stay untouched.
	if string(f.files["deepseek-v4.meta"]) != string(before[4].Content) {
		t.Fatal("meta changed")
	}
	for _, name := range []string{"mode", "baseUrl", "model"} {
		other, err := DecryptValue(ids, f.files[Path("deepseek-v4", name)], "deepseek-v4", name)
		if err != nil {
			t.Fatal(err)
		}
		if other.Version != 1 {
			t.Fatalf("%s version = %d", name, other.Version)
		}
	}
}

func TestSetRejectsUnknownFieldAndNames(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	tpl := Templates["llm"]
	if err := Add(clientFor(f), tpl, "p", validValues()); err != nil {
		t.Fatal(err)
	}
	if err := Set(clientFor(f), tpl, "p", "nope", []byte("x")); err == nil {
		t.Fatal("expected unknown field error")
	}
	if err := Set(clientFor(f), tpl, "../evil", "api-key", []byte("x")); err == nil {
		t.Fatal("expected profile error")
	}
	if err := Set(clientFor(f), tpl, "p", "a/b", []byte("x")); err == nil {
		t.Fatal("expected field error")
	}
}

func TestSetRequiresMeta(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	if err := Set(clientFor(f), Templates["llm"], "p", "api-key", []byte("sk-12345678")); err == nil {
		t.Fatal("expected meta error")
	}
}

func TestSetValidatesNewValue(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	if err := Add(clientFor(f), Templates["llm"], "p", validValues()); err != nil {
		t.Fatal(err)
	}
	if err := Set(clientFor(f), Templates["llm"], "p", "api-key", []byte("short")); err == nil {
		t.Fatal("expected validation error")
	}
	if err := Set(clientFor(f), Templates["llm"], "p", "mode", []byte("azure")); err == nil {
		t.Fatal("expected enum error")
	}
}

func TestSetWipesCallerValue(t *testing.T) {
	initTestHome(t, "o/r")
	f := newFakeGitHub(t)
	t.Chdir(t.TempDir())
	if err := Add(clientFor(f), Templates["llm"], "p", validValues()); err != nil {
		t.Fatal(err)
	}
	v := []byte("sk-rotated-123456")
	if err := Set(clientFor(f), Templates["llm"], "p", "api-key", v); err != nil {
		t.Fatal(err)
	}
	for _, b := range v {
		if b != 0 {
			t.Fatal("caller buffer not wiped")
		}
	}
}
