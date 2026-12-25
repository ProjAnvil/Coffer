// Package coffer loads Coffer secrets into process memory at application start.
package coffer

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"filippo.io/age"
	"gopkg.in/yaml.v3"
)

// Fields is the pinned llm v1 template, kept for compatibility: callers
// that pinned an llm-template profile can still reference these names.
// Profiles created with free-form fields carry their field list in the
// commit-pinned .meta; Load reads it from there.
var Fields = []string{"mode", "baseUrl", "api-key", "model"}

// Fetcher downloads one vault file from a pinned commit.
type Fetcher interface {
	Fetch(path string) ([]byte, error)
}

// Options configures Load. Leave ConfigPath/Profile empty to use defaults.
type Options struct {
	ConfigPath  string
	Profile     string
	Repo        string
	Commit      string // optional 40-hex pin; wins over Branch
	Branch      string // optional branch when Commit is empty; default main
	Identity    string // identity content or path; empty resolves automatically
	Token       string
	APIBase     string // optional API base override
	Fetcher     Fetcher
	MinVersions map[string]int
}

// Result holds plaintext in memory only. Callers must not persist it.
type Result struct {
	Profile  string
	Template string
	Values   map[string]string
	Versions map[string]int
}

// Get returns one field value.
func (r *Result) Get(field string) (string, bool) {
	v, ok := r.Values[field]
	return v, ok
}

// ApplyEnv copies selected fields into process environment variables.
func (r *Result) ApplyEnv(mapping map[string]string) {
	for field, name := range mapping {
		if v, ok := r.Values[field]; ok {
			_ = os.Setenv(name, v)
		}
	}
}

type projectConfig struct {
	Profile string `yaml:"profile"`
	Repo    string `yaml:"repo"`
	Commit  string `yaml:"commit,omitempty"`
	Branch  string `yaml:"branch,omitempty"`
}

var (
	branchRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	commitRe = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

func validateBranch(branch string) error {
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

// ref returns the Git ref to read: commit pin wins over branch.
func (c *projectConfig) ref() string {
	if c.Commit != "" {
		return c.Commit
	}
	if c.Branch != "" {
		return c.Branch
	}
	return "main"
}

// DecryptFunc decrypts one ciphertext with the supplied identities.
type DecryptFunc func(ids []age.Identity, cipher []byte) ([]byte, error)

// Load fetches meta plus every field ciphertext and decrypts them in memory.
func Load(opts Options) (*Result, error) {
	cfg, err := resolveConfig(opts)
	if err != nil {
		return nil, err
	}
	ids, err := loadIdentities(opts.Identity)
	if err != nil {
		return nil, err
	}
	f := opts.Fetcher
	if f == nil {
		f = NewGitHubFetcher(cfg.Repo, cfg.ref(), opts.Token, opts.APIBase)
	}
	res, err := loadWith(f, ids, decryptAge, cfg, opts.MinVersions)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func resolveConfig(opts Options) (*projectConfig, error) {
	var c projectConfig
	if opts.ConfigPath != "" || (opts.Profile == "" && opts.Repo == "" && opts.Commit == "" && opts.Branch == "") {
		p := opts.ConfigPath
		if p == "" {
			p = "coffer.yaml"
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("read project config: %w", err)
		}
		if err := yaml.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("parse project config: %w", err)
		}
	} else {
		c = projectConfig{Profile: opts.Profile, Repo: opts.Repo, Commit: opts.Commit, Branch: opts.Branch}
	}
	return validateConfig(&c)
}

func validateConfig(c *projectConfig) (*projectConfig, error) {
	if c.Profile == "" {
		return nil, fmt.Errorf("profile is required")
	}
	parts := strings.Split(c.Repo, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return nil, fmt.Errorf("invalid repo %q: want owner/repo", c.Repo)
	}
	if c.Commit != "" {
		if !commitRe.MatchString(c.Commit) {
			return nil, fmt.Errorf("invalid commit %q: want 40 lowercase hex chars", c.Commit)
		}
		return c, nil
	}
	if c.Branch != "" {
		if err := validateBranch(c.Branch); err != nil {
			return nil, err
		}
	}
	return c, nil
}

func loadIdentities(explicit string) ([]age.Identity, error) {
	ref := explicit
	if ref == "" {
		ref = os.Getenv("COFFER_IDENTITY")
	}
	// age-keygen files may have comment lines before the key. A path never
	// contains a newline or the key prefix.
	isContent := strings.Contains(ref, "AGE-SECRET-KEY-") &&
		(strings.Contains(ref, "\n") || strings.HasPrefix(ref, "AGE-SECRET-KEY-"))
	var content string
	if ref != "" {
		if isContent {
			content = ref
		} else {
			b, err := os.ReadFile(ref)
			if err != nil {
				return nil, fmt.Errorf("read identity: %w", err)
			}
			content = string(b)
		}
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		b, err := os.ReadFile(filepath.Join(home, ".config", "coffer", "identity"))
		if err != nil {
			return nil, fmt.Errorf("read identity: %w (run 'coffer init' first)", err)
		}
		content = string(b)
	}
	ids, err := age.ParseIdentities(strings.NewReader(content))
	if err != nil {
		return nil, fmt.Errorf("parse identity: %w", err)
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("no identities")
	}
	return ids, nil
}

func decryptAge(ids []age.Identity, cipher []byte) ([]byte, error) {
	r, err := age.Decrypt(bytes.NewReader(cipher), ids...)
	if err != nil {
		return nil, fmt.Errorf("decrypt: %w", err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	return b, nil
}

func loadWith(f Fetcher, ids []age.Identity, decrypt DecryptFunc, cfg *projectConfig, floor map[string]int) (*Result, error) {
	metaRaw, err := f.Fetch(cfg.Profile + ".meta")
	if err != nil {
		return nil, fmt.Errorf("fetch meta: %w", err)
	}
	m, err := parseMeta(metaRaw, cfg.Profile)
	if err != nil {
		return nil, err
	}
	res := &Result{
		Profile:  cfg.Profile,
		Template: m.Template.ID,
		Values:   make(map[string]string, len(m.Template.Fields)),
		Versions: make(map[string]int, len(m.Template.Fields)),
	}
	// The field list is pinned by the .meta at the pinned commit - repo
	// content under the pin defines the fields, rotation stays explicit.
	for _, field := range m.Template.Fields {
		cipher, err := f.Fetch(cfg.Profile + "." + field + ".coffer")
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", field, err)
		}
		plain, err := decrypt(ids, cipher)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		env, err := parseEnvelope(plain, cfg.Profile, field)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", field, err)
		}
		defer clear(plain)
		if env.Version < 1 {
			return nil, fmt.Errorf("%s: invalid version %d", field, env.Version)
		}
		if min, ok := floor[field]; ok && env.Version < min {
			return nil, fmt.Errorf("%s: version %d below floor %d", field, env.Version, min)
		}
		res.Values[field] = env.Value
		res.Versions[field] = env.Version
	}
	return res, nil
}

type meta struct {
	Profile  string `json:"profile"`
	Template struct {
		ID      string   `json:"id"`
		Version int      `json:"version"`
		Fields  []string `json:"fields"`
	} `json:"template"`
}

func parseMeta(b []byte, profile string) (*meta, error) {
	var m meta
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("parse meta: %w", err)
	}
	if m.Profile != profile {
		return nil, fmt.Errorf("meta profile mismatch: got %s, want %s", m.Profile, profile)
	}
	// The pinned llm v1 template keeps its compile-time field list; any
	// other template id reads its fields from the commit-pinned meta
	// itself (free-form --fields profiles). The pin, not live repo state,
	// defines the surface either way.
	if m.Template.ID == "llm" {
		if len(m.Template.Fields) != len(Fields) {
			return nil, fmt.Errorf("meta fields do not match llm v1")
		}
		for i, name := range m.Template.Fields {
			if name != Fields[i] {
				return nil, fmt.Errorf("meta field %q does not match llm v1", name)
			}
		}
	} else if len(m.Template.Fields) == 0 {
		return nil, fmt.Errorf("meta carries no field list")
	}
	return &m, nil
}

type envelope struct {
	Profile string `json:"profile"`
	Field   string `json:"field"`
	Value   string `json:"value"`
	Version int    `json:"version"`
}

func parseEnvelope(b []byte, profile, field string) (*envelope, error) {
	var e envelope
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("parse envelope: %w", err)
	}
	if e.Profile != profile || e.Field != field {
		return nil, fmt.Errorf("envelope mismatch: got %s/%s, want %s/%s", e.Profile, e.Field, profile, field)
	}
	return &e, nil
}

// GitHubFetcher reads files at a ref through the binary-safe Git Blobs API.
type GitHubFetcher struct {
	Owner, Repo, Ref, Token, APIBase string
	HTTP                             *http.Client
}

// NewGitHubFetcher builds the default fetcher.
func NewGitHubFetcher(repo, ref, token, apiBase string) *GitHubFetcher {
	parts := strings.SplitN(repo, "/", 2)
	if token == "" {
		token = os.Getenv("COFFER_TOKEN")
		if token == "" {
			token = os.Getenv("GITHUB_TOKEN")
		}
	}
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	return &GitHubFetcher{
		Owner: parts[0], Repo: parts[1], Ref: ref, Token: token,
		APIBase: apiBase, HTTP: &http.Client{Timeout: 30 * time.Second},
	}
}

// Fetch returns raw bytes of one file at the configured ref.
func (f *GitHubFetcher) Fetch(path string) ([]byte, error) {
	contentsURL := f.APIBase + "/repos/" + f.Owner + "/" + f.Repo + "/contents/" + path + "?ref=" + url.QueryEscape(f.Ref)
	var file struct {
		SHA string `json:"sha"`
	}
	if err := f.getJSON(contentsURL, &file); err != nil {
		return nil, err
	}
	if len(file.SHA) != 40 {
		return nil, fmt.Errorf("invalid blob sha %q", file.SHA)
	}
	var blob struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := f.getJSON(f.APIBase+"/repos/"+f.Owner+"/"+f.Repo+"/git/blobs/"+file.SHA, &blob); err != nil {
		return nil, err
	}
	if blob.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected blob encoding %q", blob.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
}

func (f *GitHubFetcher) getJSON(url string, out any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	if f.Token != "" {
		req.Header.Set("Authorization", "Bearer "+f.Token)
	}
	resp, err := f.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, out)
}
