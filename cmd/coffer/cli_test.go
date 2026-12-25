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
	mu        sync.Mutex
	files     map[string][]byte
	puts      []string
	rejectRef string
	srv       *httptest.Server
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
	if v.rejectRef != "" && r.URL.Query().Get("ref") == v.rejectRef {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	switch r.Method {
	case http.MethodGet:
		if path == "" {
			out := make([]core.RemoteEntry, 0, len(v.files))
			for name, b := range v.files {
				out = append(out, core.RemoteEntry{Name: name, Path: name, SHA: v.sha(b), Size: len(b), Type: "file"})
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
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

	// list: five vault files, paged in groups of two.
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"list", "--page-size", "2"}, []string{"page 1/3, showing 1-2 of 5", "next: --page 2", "KIND"}},
		{[]string{"list", "--page", "2", "--page-size", "2"}, []string{"page 2/3, showing 3-4 of 5", "next: --page 3", "prev: --page 1"}},
		{[]string{"list", "--all"}, []string{"5 entries"}},
		{[]string{"list"}, []string{"5 entries"}},
		{[]string{"search", "api-key"}, []string{"deepseek-v4.api-key.coffer", "kv", "1 entries"}},
		{[]string{"search", "^deepseek-v4\\."}, []string{"5 entries"}},
		{[]string{"search", "zzz"}, []string{"no matching key files"}},
	} {
		root := newRootCmd()
		var buf strings.Builder
		root.SetOut(&buf)
		root.SetArgs(tc.args)
		if err := root.Execute(); err != nil {
			t.Fatalf("%v: %v", tc.args, err)
		}
		for _, w := range tc.want {
			if !strings.Contains(buf.String(), w) {
				t.Fatalf("%v: missing %q in\n%s", tc.args, w, buf.String())
			}
		}
	}
	root := newRootCmd()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetArgs([]string{"search", "["})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "invalid regex") {
		t.Fatalf("want invalid regex error, got %v", err)
	}
	root = newRootCmd()
	root.SetOut(&buf)
	root.SetArgs([]string{"list", "--page", "9"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("want out of range error, got %v", err)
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
