package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds local settings. Token is never written to disk.
type Config struct {
	Repo   string `yaml:"repo"`
	Branch string `yaml:"branch"`
	Token  string `yaml:"-"`
}

// Dir returns the local Coffer config directory.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "coffer"), nil
}

// IdentityPath returns the private key path.
func IdentityPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "identity"), nil
}

// RecipientPath returns the public key path.
func RecipientPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "recipient"), nil
}

// ConfigPath returns the config file path.
func ConfigPath() (string, error) {
	d, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, "config.yaml"), nil
}

// ValidateRepo checks the owner/repo form of a vault address.
func ValidateRepo(repo string) error {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.TrimSpace(repo) != repo {
		return fmt.Errorf("invalid repo %q: want owner/repo", repo)
	}
	return nil
}

// LoadConfig reads config.yaml and resolves the token from the environment.
func LoadConfig() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, fmt.Errorf("read config: %w (run 'coffer init' first)", err)
	}
	var c Config
	if err := yaml.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if err := ValidateRepo(c.Repo); err != nil {
		return nil, err
	}
	if c.Branch == "" {
		c.Branch = "main"
	}
	c.Token = os.Getenv("COFFER_TOKEN")
	if c.Token == "" {
		c.Token = os.Getenv("GITHUB_TOKEN")
	}
	if c.Token == "" {
		return nil, fmt.Errorf("missing token: set COFFER_TOKEN or GITHUB_TOKEN")
	}
	return &c, nil
}
