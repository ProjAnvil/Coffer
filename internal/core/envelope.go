package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"filippo.io/age"
)

// Envelope is the plaintext inside a .coffer file.
type Envelope struct {
	Profile   string `json:"profile"`
	Field     string `json:"field"`
	Value     string `json:"value"`
	Version   int    `json:"version"`
	UpdatedAt string `json:"updated_at"`
}

// EncryptValue builds an envelope and encrypts it to the recipients.
func EncryptValue(recipients []age.Recipient, profile, field string, value []byte, version int) ([]byte, error) {
	if err := ValidateProfile(profile); err != nil {
		return nil, err
	}
	if err := ValidateField(field); err != nil {
		return nil, err
	}
	e := Envelope{
		Profile:   profile,
		Field:     field,
		Value:     string(value),
		Version:   version,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	plain, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	defer clear(plain)

	out := &bytes.Buffer{}
	w, err := age.Encrypt(out, recipients...)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	if _, err := w.Write(plain); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// DecryptValue decrypts a .coffer file and validates the envelope against the path.
func DecryptValue(identities []age.Identity, ciphertext []byte, profile, field string) (*Envelope, error) {
	r, err := age.Decrypt(bytes.NewReader(ciphertext), identities...)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	defer clear(plain)

	var e Envelope
	if err := json.Unmarshal(plain, &e); err != nil {
		return nil, fmt.Errorf("parse envelope: %w", err)
	}
	if e.Profile != profile || e.Field != field {
		return nil, fmt.Errorf("envelope mismatch: got %s/%s, want %s/%s", e.Profile, e.Field, profile, field)
	}
	return &e, nil
}
