package core

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ErrNotFound means the remote file does not exist.
var ErrNotFound = errors.New("remote file not found")

// Client talks to the GitHub Contents API.
type Client struct {
	Token   string
	Owner   string
	Repo    string
	Branch  string
	HTTP    *http.Client
	BaseURL string // overrides https://api.github.com; used by tests
	RawBase string // overrides https://raw.githubusercontent.com; used by tests
}

// NewClient builds a client from local config.
func NewClient(c *Config) *Client {
	parts := strings.SplitN(c.Repo, "/", 2)
	return &Client{
		Token:   c.Token,
		Owner:   parts[0],
		Repo:    parts[1],
		Branch:  c.Branch,
		HTTP:    &http.Client{Timeout: 30 * time.Second},
		BaseURL: os.Getenv("COFFER_API_BASE"), // test-only override
		RawBase: os.Getenv("COFFER_RAW_BASE"), // test-only override
	}
}

func (c *Client) endpoint(path string) string {
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	return base + "/repos/" + c.Owner + "/" + c.Repo + "/contents/" + path
}

func (c *Client) do(req *http.Request, out any) error {
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-GitHub-Api-Version", "2026-03-10")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GitHub API %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("parse response: %w", err)
		}
	}
	return nil
}

// FileResponse is the Contents API payload for one file.
type FileResponse struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	SHA      string `json:"sha"`
}

// Get fetches one file. ref may be a branch or a commit SHA.
func (c *Client) Get(path, ref string) (*FileResponse, error) {
	u := c.endpoint(path)
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var f FileResponse
	if err := c.do(req, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// List fetches a Contents API directory listing at ref. path may be empty for
// the repository root.
func (c *Client) List(path, ref string) ([]RemoteEntry, error) {
	u := c.endpoint(path)
	if ref != "" {
		u += "?ref=" + url.QueryEscape(ref)
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var entries []RemoteEntry
	if err := c.do(req, &entries); err != nil {
		return nil, err
	}
	return entries, nil
}

// Bytes decodes the base64 content.
func (f *FileResponse) Bytes() ([]byte, error) {
	if f.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected encoding %q", f.Encoding)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return nil, err
	}
	return b, nil
}

// BlobResponse is the Git Blobs API payload. Unlike the Contents API "content"
// field, its base64 is binary-safe: GitHub re-encodes Contents API content as
// UTF-8, which corrupts the binary payload of an age file.
type BlobResponse struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
	Size     int    `json:"size"`
}

// GetBlob fetches raw blob bytes by git blob SHA.
func (c *Client) GetBlob(sha string) ([]byte, error) {
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	u := base + "/repos/" + c.Owner + "/" + c.Repo + "/git/blobs/" + sha
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	var b BlobResponse
	if err := c.do(req, &b); err != nil {
		return nil, err
	}
	if b.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected blob encoding %q", b.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(b.Content, "\n", ""))
}

// GetFileBytes fetches a file at ref through the binary-safe Git Blobs API.
func (c *Client) GetFileBytes(path, ref string) ([]byte, error) {
	f, err := c.Get(path, ref)
	if err != nil {
		return nil, err
	}
	return c.GetBlob(f.SHA)
}

// Put creates or updates one file. sha is required when the file exists.
func (c *Client) Put(path, message, sha string, content []byte) error {
	body := map[string]string{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  c.Branch,
	}
	if sha != "" {
		body["sha"] = sha
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPut, c.endpoint(path), bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, nil)
}

// RawURL returns the CDN URL for a pinned commit. SDKs use it to avoid rate limits.
func (c *Client) RawURL(commit, path string) string {
	base := c.RawBase
	if base == "" {
		base = "https://raw.githubusercontent.com"
	}
	return base + "/" + c.Owner + "/" + c.Repo + "/" + commit + "/" + path
}

// RefResponse is the Git Refs API payload for one branch.
type RefResponse struct {
	Ref    string `json:"ref"`
	Object struct {
		SHA string `json:"sha"`
	} `json:"object"`
}

func (c *Client) gitBase() string {
	base := c.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	return base + "/repos/" + c.Owner + "/" + c.Repo + "/git"
}

// GetRef reads a branch ref.
func (c *Client) GetRef(branch string) (*RefResponse, error) {
	req, err := http.NewRequest(http.MethodGet, c.gitBase()+"/ref/heads/"+branch, nil)
	if err != nil {
		return nil, err
	}
	var r RefResponse
	if err := c.do(req, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// CreateRef creates a branch at sha.
func (c *Client) CreateRef(branch, sha string) error {
	b, err := json.Marshal(map[string]string{"ref": "refs/heads/" + branch, "sha": sha})
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, c.gitBase()+"/refs", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.do(req, nil)
}

// EnsureUserBranch creates branch from the default branch head if missing.
func EnsureUserBranch(c *Client, branch string) error {
	if err := ValidateBranch(branch); err != nil {
		return err
	}
	if _, err := c.GetRef(branch); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	base := c.Branch
	if base == "" || base == branch {
		base = DefaultBranch
	}
	ref, err := c.GetRef(base)
	if err != nil {
		return err
	}
	return c.CreateRef(branch, ref.Object.SHA)
}
