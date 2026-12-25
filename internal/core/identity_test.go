package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestInitCreatesHybridKeypair(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	recipient, err := Init("ProjAnvil/coffer-vault", "dev", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(recipient, "age1") {
		t.Fatalf("recipient = %q", recipient)
	}
	d, _ := Dir()
	st, err := os.Stat(d)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0700 {
		t.Fatalf("dir mode = %o", st.Mode().Perm())
	}
	idSt, err := os.Stat(filepath.Join(d, "identity"))
	if err != nil {
		t.Fatal(err)
	}
	if idSt.Mode().Perm() != 0600 {
		t.Fatalf("identity mode = %o", idSt.Mode().Perm())
	}
	idBytes, _ := os.ReadFile(filepath.Join(d, "identity"))
	if !strings.HasPrefix(string(idBytes), "AGE-SECRET-KEY-PQ-1") {
		t.Fatalf("identity = %q", idBytes)
	}
	recBytes, _ := os.ReadFile(filepath.Join(d, "recipient"))
	if strings.TrimSpace(string(recBytes)) != recipient {
		t.Fatal("recipient file mismatch")
	}
	cfg, _ := os.ReadFile(filepath.Join(d, "config.yaml"))
	if !strings.Contains(string(cfg), "ProjAnvil/coffer-vault") || !strings.Contains(string(cfg), "dev") {
		t.Fatalf("config = %q", cfg)
	}
	if strings.Contains(string(cfg), "token") {
		t.Fatal("token must not be written to disk")
	}
}

func TestInitIsIdempotent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, err := Init("o/r", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	p, _ := IdentityPath()
	before, _ := os.ReadFile(p)
	second, err := Init("other/repo", "other", "")
	if err != nil {
		t.Fatal(err)
	}
	if second != "" {
		t.Fatalf("second init returned %q", second)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Fatal("identity was overwritten")
	}
	cfg, _ := os.ReadFile(filepath.Join(filepath.Dir(p), "config.yaml"))
	if !strings.Contains(string(cfg), "o/r") {
		t.Fatal("config was overwritten")
	}
}

func TestLoadIdentitiesAndRecipients(t *testing.T) {
	ids, rs := initTestHome(t, "o/r")
	if len(ids) != 1 || len(rs) != 1 {
		t.Fatalf("ids=%d rs=%d", len(ids), len(rs))
	}
	// recipient must be a hybrid (PQ) recipient, not a legacy X25519 one.
	if _, ok := rs[0].(*age.HybridRecipient); !ok {
		t.Fatalf("recipient type = %T, want *age.HybridRecipient", rs[0])
	}
	if _, err := EncryptValue(rs, "p", "mode", []byte("openai"), 1); err != nil {
		t.Fatal(err)
	}
}

func TestLoadIdentitiesSupportsMultipleLines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if _, err := Init("o/r", "main", ""); err != nil {
		t.Fatal(err)
	}
	p, _ := IdentityPath()
	second, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(p)
	if err := os.WriteFile(p, append(old, []byte(second.String()+"\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	ids, err := LoadIdentities()
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("identities = %d", len(ids))
	}
}

func TestLoadIdentityErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if _, err := LoadIdentities(); err == nil || !strings.Contains(err.Error(), "coffer init") {
		t.Fatalf("err = %v", err)
	}
	if _, err := LoadRecipients(); err == nil || !strings.Contains(err.Error(), "coffer init") {
		t.Fatalf("err = %v", err)
	}
	d, _ := Dir()
	_ = os.MkdirAll(d, 0700)
	_ = os.WriteFile(filepath.Join(d, "identity"), []byte("garbage\n"), 0600)
	if _, err := LoadIdentities(); err == nil {
		t.Fatal("expected parse error")
	}
}
