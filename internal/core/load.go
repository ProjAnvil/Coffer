package core

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"filippo.io/age"
	"gopkg.in/yaml.v3"
)

// Fetcher downloads one vault file from a pinned commit.
type Fetcher interface {
	Fetch(path string) ([]byte, error)
}

// ProjectConfig is the project-side coffer.yaml. It holds references, never values.
type ProjectConfig struct {
	Profile string `yaml:"profile"`
	Repo    string `yaml:"repo"`
	Commit  string `yaml:"commit"`
}

// ReadProjectConfig loads and validates a project config file.
func ReadProjectConfig(path string) (*ProjectConfig, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read project config: %w", err)
	}
	var p ProjectConfig
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("parse project config: %w", err)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// Validate checks that the config contains only references and a pinned commit.
func (p *ProjectConfig) Validate() error {
	if err := ValidateProfile(p.Profile); err != nil {
		return err
	}
	if err := ValidateRepo(p.Repo); err != nil {
		return err
	}
	if len(p.Commit) != 40 {
		return fmt.Errorf("invalid commit %q: want 40 hex chars", p.Commit)
	}
	if _, err := hex.DecodeString(p.Commit); err != nil {
		return fmt.Errorf("invalid commit %q: %w", p.Commit, err)
	}
	return nil
}

// Result holds plaintext in memory only. Callers must not persist it.
type Result struct {
	Profile  string
	Template string
	Values   map[string]string
	Versions map[string]int
}

// MinVersion is an optional per-field monotonic floor. Set it when the caller
// pins a minimum version to reject rollback to an older but valid ciphertext.
type MinVersion map[string]int

// Load fetches meta plus every field ciphertext, decrypts in memory and
// validates each envelope against its path. Nothing is written to disk.
func Load(f Fetcher, ids []age.Identity, p *ProjectConfig, floor MinVersion) (*Result, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	if f == nil {
		return nil, fmt.Errorf("nil fetcher")
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no identities")
	}

	metaRaw, err := f.Fetch(MetaPath(p.Profile))
	if err != nil {
		return nil, fmt.Errorf("fetch meta: %w", err)
	}
	m, err := ParseMeta(metaRaw, p.Profile)
	if err != nil {
		return nil, err
	}
	// Known builtin templates stay registry-authoritative. Custom
	// (--fields) profiles carry their field list in the commit-pinned
	// meta: the pin, not live repo state, defines the field surface.
	var tpl Template
	if t, err := GetTemplate(m.Template.ID); err == nil {
		tpl = t
		if len(m.Template.Fields) != len(tpl.Fields) {
			return nil, fmt.Errorf("meta fields do not match template %s", tpl.ID)
		}
		for i, name := range m.Template.Fields {
			if name != tpl.Fields[i].ID {
				return nil, fmt.Errorf("meta field %q does not match template %s", name, tpl.ID)
			}
		}
	} else {
		if len(m.Template.Fields) == 0 {
			return nil, fmt.Errorf("meta carries no field list")
		}
		tpl = Template{ID: m.Template.ID, Version: m.Template.Version}
		for _, name := range m.Template.Fields {
			tpl.Fields = append(tpl.Fields, Field{ID: name, Prompt: name, Type: "string"})
		}
	}

	res := &Result{
		Profile:  p.Profile,
		Template: tpl.ID,
		Values:   make(map[string]string, len(tpl.Fields)),
		Versions: make(map[string]int, len(tpl.Fields)),
	}
	for _, field := range tpl.Fields {
		cipher, err := f.Fetch(Path(p.Profile, field.ID))
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", field.ID, err)
		}
		env, err := DecryptValue(ids, cipher, p.Profile, field.ID)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field.ID, err)
		}
		if env.Version < 1 {
			return nil, fmt.Errorf("%s: invalid version %d", field.ID, env.Version)
		}
		if min, ok := floor[field.ID]; ok && env.Version < min {
			return nil, fmt.Errorf("%s: version %d below floor %d", field.ID, env.Version, min)
		}
		res.Values[field.ID] = env.Value
		res.Versions[field.ID] = env.Version
	}
	return res, nil
}

// GitHubFetcher reads pinned files through the Contents API. It works for
// private repos, unlike raw.githubusercontent.com.
type GitHubFetcher struct {
	*Client
	Commit string
}

// NewGitHubFetcher builds a fetcher from local config and a pinned commit.
func NewGitHubFetcher(cfg *Config, commit string) *GitHubFetcher {
	return &GitHubFetcher{Client: NewClient(cfg), Commit: commit}
}

// Fetch returns the raw bytes of one file at the pinned commit.
func (f *GitHubFetcher) Fetch(path string) ([]byte, error) {
	return f.GetFileBytes(path, f.Commit)
}

// ResultJSON is a test/debug helper. It serializes field names and versions
// only, never values.
func (r *Result) FieldSummary() ([]byte, error) {
	return json.Marshal(struct {
		Profile  string         `json:"profile"`
		Template string         `json:"template"`
		Versions map[string]int `json:"versions"`
	}{r.Profile, r.Template, r.Versions})
}
