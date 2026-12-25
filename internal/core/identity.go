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

// Init creates the Coffer keypair and local config. It is idempotent:
// an existing identity is never overwritten. When user is non-empty, the
// local config is updated with repo, branch and user even if the identity
// already exists, so --personal-branch works on existing installations.
func Init(repo, branch, user string) (string, error) {
	if err := ValidateRepo(repo); err != nil {
		return "", err
	}
	if branch == "" {
		branch = DefaultBranch
	}
	if err := ValidateBranch(branch); err != nil {
		return "", err
	}
	if user != "" {
		var err error
		user, err = NormalizeUser(user)
		if err != nil {
			return "", err
		}
	}
	d, err := Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(d, 0700); err != nil {
		return "", err
	}

	idPath := filepath.Join(d, "identity")
	_, statErr := os.Stat(idPath)
	if statErr == nil {
		if user != "" {
			if err := writeConfig(d, Config{Repo: repo, Branch: branch, User: user}); err != nil {
				return "", err
			}
		}
		return "", nil
	} else if !os.IsNotExist(statErr) {
		return "", statErr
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
	if err := writeConfig(d, Config{Repo: repo, Branch: branch, User: user}); err != nil {
		return "", err
	}
	return id.Recipient().String(), nil
}

// IdentityExists reports whether a local identity has been created.
func IdentityExists() (bool, error) {
	p, err := IdentityPath()
	if err != nil {
		return false, err
	}
	_, err = os.Stat(p)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// SaveConfig writes the local config without touching the identity.
func SaveConfig(c Config) error {
	if err := ValidateRepo(c.Repo); err != nil {
		return err
	}
	if c.Branch == "" {
		c.Branch = DefaultBranch
	}
	if err := ValidateBranch(c.Branch); err != nil {
		return err
	}
	if c.User != "" {
		var err error
		c.User, err = NormalizeUser(c.User)
		if err != nil {
			return err
		}
	}
	d, err := Dir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0700); err != nil {
		return err
	}
	return writeConfig(d, c)
}

func writeConfig(dir string, c Config) error {
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "config.yaml"), b, 0644)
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
