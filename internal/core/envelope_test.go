package core

import (
	"testing"

	"filippo.io/age"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	recipients := []age.Recipient{id.Recipient()}
	identities := []age.Identity{id}

	value := []byte("sk-test-value-1234567890")
	cipher, err := EncryptValue(recipients, "deepseek-v4", "api-key", value, 1)
	if err != nil {
		t.Fatal(err)
	}
	env, err := DecryptValue(identities, cipher, "deepseek-v4", "api-key")
	if err != nil {
		t.Fatal(err)
	}
	if env.Profile != "deepseek-v4" || env.Field != "api-key" {
		t.Fatalf("unexpected envelope: %+v", env)
	}
	if env.Value != string(value) {
		t.Fatalf("value mismatch")
	}
	if env.Version != 1 {
		t.Fatalf("version mismatch: %d", env.Version)
	}
}

func TestDecryptRejectsWrongPath(t *testing.T) {
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	cipher, err := EncryptValue([]age.Recipient{id.Recipient()}, "deepseek-v4", "api-key", []byte("sk-12345678"), 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecryptValue([]age.Identity{id}, cipher, "other", "api-key"); err == nil {
		t.Fatal("expected mismatch error")
	}
}

func TestValidateNames(t *testing.T) {
	for _, p := range []string{"../etc", "a.b", "-bad", "", "A"} {
		if err := ValidateProfile(p); err == nil {
			t.Fatalf("expected error for profile %q", p)
		}
	}
	for _, f := range []string{"../x", "a/b", "1abc", ""} {
		if err := ValidateField(f); err == nil {
			t.Fatalf("expected error for field %q", f)
		}
	}
	if err := ValidateField("api-key"); err != nil {
		t.Fatal(err)
	}
	if err := ValidateProfile("deepseek-v4"); err != nil {
		t.Fatal(err)
	}
}
