package core

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Config holds local settings. Token is never written to disk.
type Config struct {
	Repo   string `yaml:"repo"`
	Branch string `yaml:"branch"`
	User   string `yaml:"user,omitempty"`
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

const DefaultBranch = "main"

var branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)

// ValidateRepo checks the owner/repo form of a vault address.
func ValidateRepo(repo string) error {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.TrimSpace(repo) != repo {
		return fmt.Errorf("invalid repo %q: want owner/repo", repo)
	}
	return nil
}

// ValidateBranch checks a Git branch name safe for API ref parameters.
func ValidateBranch(branch string) error {
	if !branchRe.MatchString(branch) ||
		strings.Contains(branch, "..") ||
		strings.Contains(branch, "//") ||
		strings.Contains(branch, "@{") ||
		strings.HasSuffix(branch, "/") ||
		strings.HasSuffix(branch, ".lock") ||
		strings.HasSuffix(branch, ".") {
		return fmt.Errorf("invalid branch %q", branch)
	}
	return nil
}

// NormalizeUser maps an OS or configured user name to a valid profile prefix.
func NormalizeUser(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	isAlnum := func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
	}
	runes := []rune(strings.ToLower(s))
	if len(runes) == 0 || !isAlnum(runes[0]) || !isAlnum(runes[len(runes)-1]) {
		return "", fmt.Errorf("invalid user %q", raw)
	}
	for _, r := range runes {
		if r > 0x7f {
			return "", fmt.Errorf("invalid user %q: non-ASCII", raw)
		}
	}
	var b strings.Builder
	prevDash := false
	for _, r := range runes {
		if isAlnum(r) {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash {
			b.WriteByte('-')
			prevDash = true
		}
	}
	u := b.String()
	if err := ValidateProfile(u); err != nil {
		return "", fmt.Errorf("invalid user %q: %w", raw, err)
	}
	return u, nil
}

// ResolveUser returns the Coffer user name from COFFER_USER, local config,
// or the OS user name, in that order.
func ResolveUser() (string, error) {
	if raw := strings.TrimSpace(os.Getenv("COFFER_USER")); raw != "" {
		return NormalizeUser(raw)
	}
	if p, err := ConfigPath(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			var c Config
			if yaml.Unmarshal(b, &c) == nil && c.User != "" {
				return NormalizeUser(c.User)
			}
		}
	}
	if u, err := user.Current(); err == nil && u.Username != "" {
		return NormalizeUser(u.Username)
	}
	return "", fmt.Errorf("cannot resolve user: set COFFER_USER or run 'coffer init --user'")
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
