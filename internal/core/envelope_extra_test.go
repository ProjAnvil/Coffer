package core

import (
	"strings"
	"testing"

	"filippo.io/age"
)

func TestDecryptRejectsWrongIdentity(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	other, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := EncryptValue([]age.Recipient{id.Recipient()}, "p", "api-key", []byte("sk-12345678"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptValue([]age.Identity{other}, cipher, "p", "api-key"); err == nil {
		t.Fatal("expected decrypt failure")
	}
}

func TestDecryptRejectsTamperedCiphertext(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := EncryptValue([]age.Recipient{id.Recipient()}, "p", "api-key", []byte("sk-12345678"), 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(cipher), "age-encryption.org/v1") {
		t.Fatalf("unexpected age header: %q", cipher[:32])
	}
	cipher[len(cipher)-20] ^= 0xff
	if _, err := DecryptValue([]age.Identity{id}, cipher, "p", "api-key"); err == nil {
		t.Fatal("expected authentication failure")
	}
}

func TestDecryptRejectsWrongFieldAndBadEnvelope(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := EncryptValue([]age.Recipient{id.Recipient()}, "p", "api-key", []byte("sk-12345678"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptValue([]age.Identity{id}, cipher, "p", "model"); err == nil {
		t.Fatal("expected field mismatch")
	}
	env, err := DecryptValue([]age.Identity{id}, cipher, "p", "api-key")
	if err != nil {
		t.Fatal(err)
	}
	if env.Version != 1 || env.UpdatedAt == "" || env.Value != "sk-12345678" {
		t.Fatalf("envelope = %+v", env)
	}
}

func TestEncryptValueRejectsInvalidNames(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := EncryptValue([]age.Recipient{id.Recipient()}, "../evil", "mode", []byte("openai"), 1); err == nil {
		t.Fatal("expected profile error")
	}
	if _, err := EncryptValue([]age.Recipient{id.Recipient()}, "p", "a/b", []byte("openai"), 1); err == nil {
		t.Fatal("expected field error")
	}
}

func TestPathAndMetaPath(t *testing.T) {
	if got := Path("deepseek-v4", "api-key"); got != "deepseek-v4.api-key.coffer" {
		t.Fatalf("path = %s", got)
	}
	if got := MetaPath("deepseek-v4"); got != "deepseek-v4.meta" {
		t.Fatalf("meta path = %s", got)
	}
}

func TestValidateNamesExtra(t *testing.T) {
	for _, p := range []string{"ok", "a1-b2", "deepseek-v4"} {
		if err := ValidateProfile(p); err != nil {
			t.Fatalf("profile %q: %v", p, err)
		}
	}
	for _, p := range []string{"UPPER", "a_b", "a/b", "-x", "x-", "a..b", strings.Repeat("a", 64)} {
		if err := ValidateProfile(p); err == nil {
			t.Fatalf("expected error for profile %q", p)
		}
	}
	for _, f := range []string{"mode", "baseUrl", "api-key", "model", "X1"} {
		if err := ValidateField(f); err != nil {
			t.Fatalf("field %q: %v", f, err)
		}
	}
	for _, f := range []string{"1x", "a.b", "..", "a b", "-x"} {
		if err := ValidateField(f); err == nil {
			t.Fatalf("expected error for field %q", f)
		}
	}
}
