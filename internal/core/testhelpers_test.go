package core

import (
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"filippo.io/age"
)

type putRecord struct {
	Path    string
	Message string
	SHA     string
	Branch  string
	Content []byte
}

// fakeGitHub implements the subset of the Contents API that Coffer uses.
type fakeGitHub struct {
	mu      sync.Mutex
	files   map[string][]byte
	gets    []string
	puts    []putRecord
	status  int
	BaseURL string
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{files: make(map[string][]byte)}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	f.BaseURL = srv.URL
	return f
}

func (f *fakeGitHub) blobSHA(b []byte) string {
	h := sha1.New()
	h.Write([]byte("blob "))
	h.Write([]byte(itoa(len(b))))
	h.Write([]byte{0})
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))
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

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	if f.status != 0 {
		w.WriteHeader(f.status)
		return
	}
	const blobPrefix = "/repos/o/r/git/blobs/"
	if strings.HasPrefix(r.URL.Path, blobPrefix) && r.Method == http.MethodGet {
		sha := strings.TrimPrefix(r.URL.Path, blobPrefix)
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, b := range f.files {
			if f.blobSHA(b) == sha {
				_ = json.NewEncoder(w).Encode(BlobResponse{
					Content: base64.StdEncoding.EncodeToString(b), Encoding: "base64", Size: len(b),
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

	f.mu.Lock()
	defer f.mu.Unlock()

	switch r.Method {
	case http.MethodGet:
		f.gets = append(f.gets, path)
		if path == "" {
			out := make([]RemoteEntry, 0, len(f.files))
			for name, b := range f.files {
				out = append(out, RemoteEntry{
					Name: name, Path: name, SHA: f.blobSHA(b), Size: len(b), Type: "file",
				})
			}
			_ = json.NewEncoder(w).Encode(out)
			return
		}
		b, ok := f.files[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(FileResponse{
			Content:  base64.StdEncoding.EncodeToString(b),
			Encoding: "base64",
			SHA:      f.blobSHA(b),
		})
	case http.MethodPut:
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		content, err := base64.StdEncoding.DecodeString(body["content"])
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, exists := f.files[path]
		if exists && body["sha"] != f.blobSHA(f.files[path]) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if !exists && body["sha"] != "" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.puts = append(f.puts, putRecord{
			Path: path, Message: body["message"], SHA: body["sha"],
			Branch: body["branch"], Content: content,
		})
		f.files[path] = content
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"content":{},"commit":{}}`))
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func (f *fakeGitHub) snapshot() ([]putRecord, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]putRecord(nil), f.puts...), append([]string(nil), f.gets...)
}

func (f *fakeGitHub) seed(path string, b []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[path] = b
}

func clientFor(f *fakeGitHub) *Client {
	c := NewClient(&Config{Repo: "o/r", Branch: "main", Token: "test-token"})
	c.BaseURL = f.BaseURL
	return c
}

// initTestHome sets HOME to a temp dir, generates a hybrid keypair and returns
// the identities plus recipients used by the encryption side.
func initTestHome(t *testing.T, repo string) ([]age.Identity, []age.Recipient) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	if repo == "" {
		repo = "o/r"
	}
	if _, err := Init(repo, "main", ""); err != nil {
		t.Fatal(err)
	}
	ids, err := LoadIdentities()
	if err != nil {
		t.Fatal(err)
	}
	rs, err := LoadRecipients()
	if err != nil {
		t.Fatal(err)
	}
	return ids, rs
}

func newRecordingServer(t *testing.T, onReq func(*http.Request)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		onReq(r)
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// fileFetcher serves vault files from a map, for Load tests.
type fileFetcher struct {
	files map[string][]byte
	calls []string
}

func (f *fileFetcher) Fetch(path string) ([]byte, error) {
	f.calls = append(f.calls, path)
	b, ok := f.files[path]
	if !ok {
		return nil, ErrNotFound
	}
	return b, nil
}
