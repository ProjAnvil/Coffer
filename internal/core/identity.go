package core

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"gopkg.in/yaml.v3"
)

// Init creates the Coffer keypair and local config. It is idempotent.
func Init(repo, branch string) (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0700); err != nil {
		return "", err
	}

	idPath := filepath.Join(d, "identity")
	if _, err := os.Stat(idPath); err == nil {
		return "", nil
	} else if !os.IsNotExist(err) {
		return "", err
	}

	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return "", fmt.Errorf("generate hybrid identity: %w", err)
	}
	if err := os.WriteFile(idPath, []byte(id.String()+"\n"), 0600); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(d, "recipient"), []byte(id.Recipient().String()+"\n"), 0644); err != nil {
		return "", err
	}

	if branch == "" {
		branch = "main"
	}
	b, err := yaml.Marshal(Config{Repo: repo, Branch: branch})
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(d, "config.yaml"), b, 0644); err != nil {
		return "", err
	}
	return id.Recipient().String(), nil
}

// LoadIdentities reads the identity. COFFER_IDENTITY may hold the identity
// content or a path. Multiple lines support key rotation.
func LoadIdentities() ([]age.Identity, error) {
	ref := os.Getenv("COFFER_IDENTITY")
	isContent := strings.Contains(ref, "AGE-SECRET-KEY-") &&
		(strings.Contains(ref, "\n") || strings.HasPrefix(ref, "AGE-SECRET-KEY-"))
	var r io.Reader
	if isContent {
		r = strings.NewReader(ref)
	} else {
		p := ref
		if p == "" {
			var err error
			p, err = IdentityPath()
			if err != nil {
				return nil, err
			}
		}
		f, err := os.Open(p)
		if err != nil {
			return nil, fmt.Errorf("open identity: %w (run 'coffer init' first)", err)
		}
		defer f.Close()
		r = f
	}
	ids, err := age.ParseIdentities(r)
	if err != nil {
		return nil, fmt.Errorf("parse identity: %w", err)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no identities")
	}
	return ids, nil
}

// LoadRecipients reads the recipient file.
func LoadRecipients() ([]age.Recipient, error) {
	p, err := RecipientPath()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, fmt.Errorf("open recipient: %w (run 'coffer init' first)", err)
	}
	defer f.Close()
	// Reject legacy X25519-only recipients. Coffer writes PQ hybrid keys only.
	rs, err := age.ParsePostQuantumRecipients(f)
	if err != nil {
		return nil, fmt.Errorf("parse recipient: %w", err)
	}
	return rs, nil
}
