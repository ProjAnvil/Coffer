package main

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ProjAnvil/coffer/internal/core"
)

type vaultServer struct {
	mu    sync.Mutex
	files map[string][]byte
	puts  []string
	srv   *httptest.Server
}

func newVaultServer(t *testing.T) *vaultServer {
	t.Helper()
	v := &vaultServer{files: make(map[string][]byte)}
	v.srv = httptest.NewServer(http.HandlerFunc(v.serve))
	t.Cleanup(v.srv.Close)
	t.Setenv("COFFER_API_BASE", v.srv.URL)
	return v
}

func (v *vaultServer) sha(b []byte) string {
	h := sha1.Sum([]byte("blob " + itoa(len(b)) + "\x00" + string(b)))
	return hex.EncodeToString(h[:])
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func (v *vaultServer) serve(w http.ResponseWriter, r *http.Request) {
	const blobPrefix = "/repos/o/r/git/blobs/"
	if strings.HasPrefix(r.URL.Path, blobPrefix) && r.Method == http.MethodGet {
		sha := strings.TrimPrefix(r.URL.Path, blobPrefix)
		v.mu.Lock()
		defer v.mu.Unlock()
		for _, b := range v.files {
			if v.sha(b) == sha {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"content": base64.StdEncoding.EncodeToString(b), "encoding": "base64", "size": len(b),
				})
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		return
	}
	const prefix = "/repos/o/r/contents/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, prefix)
	v.mu.Lock()
	defer v.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		b, ok := v.files[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"content": base64.StdEncoding.EncodeToString(b), "encoding": "base64", "sha": v.sha(b),
		})
	case http.MethodPut:
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		b, err := base64.StdEncoding.DecodeString(body["content"])
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if old, ok := v.files[path]; ok && body["sha"] != v.sha(old) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		v.puts = append(v.puts, path)
		v.files[path] = b
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}
}

// TestCLIFullWorkflow drives init -> add -> set -> verify through cobra in
// line mode against a local fake of the GitHub Contents API.
func TestCLIFullWorkflow(t *testing.T) {
	v := newVaultServer(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COFFER_TOKEN", "test-token")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("COFFER_NO_TUI", "1")
	forceNoTUI = false
	work := t.TempDir()
	t.Chdir(work)

	run := func(args ...string) error {
		root := newRootCmd()
		root.SetArgs(args)
		return root.Execute()
	}
	if err := run("init", "--repo", "o/r"); err != nil {
		t.Fatal(err)
	}

	old := lineReader
	t.Cleanup(func() { lineReader = old })
	lineReader = bufio.NewReader(strings.NewReader("deepseek-v4\nopenai\nhttps://api.deepseek.com/v1\ndeepseek-v4\n"))
	t.Setenv("COFFER_API_KEY", "sk-test-1234567890")
	if err := run("add", "--template", "llm"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"deepseek-v4.mode.coffer",
		"deepseek-v4.baseUrl.coffer",
		"deepseek-v4.api-key.coffer",
		"deepseek-v4.model.coffer",
		"deepseek-v4.meta",
	}
	if strings.Join(v.puts, ",") != strings.Join(want, ",") {
		t.Fatalf("put order = %v", v.puts)
	}

	ids, err := core.LoadIdentities()
	if err != nil {
		t.Fatal(err)
	}
	env, err := core.DecryptValue(ids, v.files["deepseek-v4.api-key.coffer"], "deepseek-v4", "api-key")
	if err != nil {
		t.Fatal(err)
	}
	if env.Value != "sk-test-1234567890" || env.Version != 1 {
		t.Fatalf("envelope = %+v", env)
	}

	lineReader = bufio.NewReader(strings.NewReader(""))
	t.Setenv("COFFER_API_KEY", "sk-rotated-9876543210")
	if err := run("set", "--profile", "deepseek-v4", "--field", "api-key"); err != nil {
		t.Fatal(err)
	}
	env, err = core.DecryptValue(ids, v.files["deepseek-v4.api-key.coffer"], "deepseek-v4", "api-key")
	if err != nil {
		t.Fatal(err)
	}
	if env.Value != "sk-rotated-9876543210" || env.Version != 2 {
		t.Fatalf("rotated envelope = %+v", env)
	}

	cfg := "profile: deepseek-v4\nrepo: o/r\ncommit: " + strings.Repeat("a", 40) + "\n"
	if err := os.WriteFile(filepath.Join(work, "coffer.yaml"), []byte(cfg), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run("verify", "--config", "coffer.yaml"); err != nil {
		t.Fatal(err)
	}
}

func TestInitPromptsForVaultRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("COFFER_REPO", "")
	old := lineReader
	t.Cleanup(func() { lineReader = old })
	lineReader = bufio.NewReader(strings.NewReader("ProjAnvil/coffer-vault\n"))
	root := newRootCmd()
	root.SetArgs([]string{"init"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	d, _ := core.Dir()
	b, err := os.ReadFile(filepath.Join(d, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ProjAnvil/coffer-vault") {
		t.Fatalf("config = %q", b)
	}
}

func TestInitRejectsBadVaultRepo(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := newRootCmd()
	root.SetArgs([]string{"init", "--repo", "bad"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected invalid repo error")
	}
}
