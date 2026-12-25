package coffer

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"filippo.io/age"
)

const testCommit = "9f2c1ab0e5d3c8f7a6b4c2d1e0f9a8b7c6d5e4f3"

type mapFetcher struct {
	files map[string][]byte
	calls []string
}

func (f *mapFetcher) Fetch(path string) ([]byte, error) {
	f.calls = append(f.calls, path)
	b, ok := f.files[path]
	if !ok {
		return nil, os.ErrNotExist
	}
	return b, nil
}

// fixture returns a PQ hybrid identity, a fake vault and the expected values.
func fixture(t *testing.T) (string, *mapFetcher, map[string]string) {
	t.Helper()
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"mode": "openai", "baseUrl": "https://api.deepseek.com/v1",
		"api-key": "sk-fixture-key-1234567890", "model": "deepseek-v4",
	}
	metaBytes, _ := json.Marshal(map[string]any{
		"schema_version": 1, "profile": "demo",
		"template": map[string]any{"id": "llm", "version": 1, "fields": Fields},
		"version":  1,
	})
	f := &mapFetcher{files: map[string][]byte{"demo.meta": metaBytes}}
	for _, field := range Fields {
		env, _ := json.Marshal(map[string]any{
			"profile": "demo", "field": field, "value": values[field],
			"version": 1, "updated_at": "2026-12-18T00:00:00Z",
		})
		out := &bytes.Buffer{}
		w, err := age.Encrypt(out, id.Recipient())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(env); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		f.files["demo."+field+".coffer"] = out.Bytes()
	}
	return id.String(), f, values
}

func testOptions(identity string, f Fetcher) Options {
	return Options{Profile: "demo", Repo: "o/r", Commit: testCommit, Identity: identity, Fetcher: f}
}

func TestLoadDecryptsInMemory(t *testing.T) {
	identity, f, values := fixture(t)
	res, err := Load(testOptions(identity, f))
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range values {
		if res.Values[k] != v {
			t.Fatalf("%s = %q, want %q", k, res.Values[k], v)
		}
		if got, ok := res.Get(k); !ok || got != v {
			t.Fatalf("Get(%s) = %q, %v", k, got, ok)
		}
	}
	if res.Template != "llm" || res.Profile != "demo" {
		t.Fatalf("result = %+v", res)
	}
	want := []string{"demo.meta", "demo.mode.coffer", "demo.baseUrl.coffer",
		"demo.api-key.coffer", "demo.model.coffer"}
	if strings.Join(f.calls, ",") != strings.Join(want, ",") {
		t.Fatalf("fetch order = %v", f.calls)
	}
	res.ApplyEnv(map[string]string{"api-key": "OPENAI_API_KEY"})
	if os.Getenv("OPENAI_API_KEY") != values["api-key"] {
		t.Fatal("ApplyEnv did not set the variable")
	}
}

func TestLoadRejectsTampering(t *testing.T) {
	t.Run("wrong profile", func(t *testing.T) {
		id, f, _ := fixture(t)
		o := testOptions(id, f)
		o.Profile = "other"
		if _, err := Load(o); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("bad commit", func(t *testing.T) {
		id, f, _ := fixture(t)
		o := testOptions(id, f)
		o.Commit = "abc"
		if _, err := Load(o); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("version floor", func(t *testing.T) {
		id, f, _ := fixture(t)
		o := testOptions(id, f)
		o.MinVersions = map[string]int{"api-key": 2}
		if _, err := Load(o); err == nil {
			t.Fatal("expected floor error")
		}
	})
	t.Run("corrupted ciphertext", func(t *testing.T) {
		id, f, _ := fixture(t)
		b := f.files["demo.api-key.coffer"]
		b[len(b)-5] ^= 0xff
		if _, err := Load(testOptions(id, f)); err == nil {
			t.Fatal("expected decrypt failure")
		}
	})
	t.Run("ciphertext copied to wrong field", func(t *testing.T) {
		id, f, _ := fixture(t)
		f.files["demo.model.coffer"] = f.files["demo.api-key.coffer"]
		if _, err := Load(testOptions(id, f)); err == nil {
			t.Fatal("expected envelope mismatch")
		}
	})
	t.Run("missing field", func(t *testing.T) {
		id, f, _ := fixture(t)
		delete(f.files, "demo.model.coffer")
		if _, err := Load(testOptions(id, f)); err == nil {
			t.Fatal("expected fetch error")
		}
	})
	t.Run("meta field injection", func(t *testing.T) {
		id, f, _ := fixture(t)
		m, _ := json.Marshal(map[string]any{
			"profile": "demo", "template": map[string]any{
				"id": "llm", "version": 1, "fields": []string{"mode", "baseUrl", "api-key", "evil"},
			},
		})
		f.files["demo.meta"] = m
		if _, err := Load(testOptions(id, f)); err == nil {
			t.Fatal("expected template mismatch")
		}
	})
}

func TestLoadFromConfigFile(t *testing.T) {
	identity, f, values := fixture(t)
	p := t.TempDir() + "/coffer.yaml"
	if err := os.WriteFile(p, []byte("profile: demo\nrepo: o/r\ncommit: "+testCommit+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := Load(Options{ConfigPath: p, Identity: identity, Fetcher: f})
	if err != nil {
		t.Fatal(err)
	}
	if res.Values["api-key"] != values["api-key"] {
		t.Fatal("value mismatch")
	}
}

func TestLoadWithBranchRef(t *testing.T) {
	identity, f, values := fixture(t)
	p := t.TempDir() + "/coffer.yaml"
	if err := os.WriteFile(p, []byte("profile: demo\nrepo: o/r\nbranch: users/alice\n"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := Load(Options{ConfigPath: p, Identity: identity, Fetcher: f})
	if err != nil {
		t.Fatal(err)
	}
	if res.Values["api-key"] != values["api-key"] {
		t.Fatal("value mismatch")
	}
	o := testOptions(identity, f)
	o.Commit = ""
	o.Branch = "users/alice"
	if res2, err := Load(o); err != nil || res2.Values["api-key"] != values["api-key"] {
		t.Fatalf("branch option load: %v", err)
	}
	o.Branch = "bad..branch"
	if _, err := Load(o); err == nil {
		t.Fatal("expected branch validation error")
	}
	if _, err := validateConfig(&projectConfig{Profile: "demo", Repo: "o/r"}); err != nil {
		t.Fatal(err)
	}
}

func TestLoadIdentityResolution(t *testing.T) {
	t.Setenv("COFFER_IDENTITY", "")
	if _, err := loadIdentities("not-a-key-and-not-a-file"); err == nil {
		t.Fatal("expected read error")
	}
	if _, err := loadIdentities("AGE-SECRET-KEY-PQ-1NOTVALID"); err == nil {
		t.Fatal("expected parse error")
	}
	path := t.TempDir() + "/identity"
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	ids, err := loadIdentities(path)
	if err != nil || len(ids) != 1 {
		t.Fatalf("ids=%d err=%v", len(ids), err)
	}
	t.Setenv("COFFER_IDENTITY", id.String())
	ids, err = loadIdentities("")
	if err != nil || len(ids) != 1 {
		t.Fatalf("env ids=%d err=%v", len(ids), err)
	}
}

func TestGitHubFetcherTwoStepBinarySafe(t *testing.T) {
	cipher := []byte{0x00, 0xff, 0xfe, 0x80, 0x01}
	blobSHA := "6abd0cbc9d4d66c1d69ece0b92b71fa3742be26a"
	var contentsCalls, blobCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/contents/"):
			contentsCalls++
			if r.URL.Query().Get("ref") != testCommit {
				t.Errorf("ref = %q", r.URL.Query().Get("ref"))
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": blobSHA})
		case strings.Contains(r.URL.Path, "/git/blobs/"):
			blobCalls++
			_ = json.NewEncoder(w).Encode(map[string]any{
				"content": base64.StdEncoding.EncodeToString(cipher), "encoding": "base64",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	f := NewGitHubFetcher("o/r", testCommit, "token", srv.URL)
	got, err := f.Fetch("demo.api-key.coffer")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, cipher) {
		t.Fatalf("got %v, want %v", got, cipher)
	}
	if contentsCalls != 1 || blobCalls != 1 {
		t.Fatalf("calls: contents=%d blobs=%d", contentsCalls, blobCalls)
	}
}

func TestRealVault(t *testing.T) {
	if os.Getenv("COFFER_SDK_E2E") != "1" {
		t.Skip("set COFFER_SDK_E2E=1")
	}
	commit := os.Getenv("COFFER_SDK_COMMIT")
	if commit == "" {
		t.Skip("set COFFER_SDK_COMMIT to the vault head sha")
	}
	res, err := Load(Options{
		Profile: "deepseek-v4", Repo: "ProjAnvil/coffer-vault", Commit: commit,
		Token: os.Getenv("COFFER_TOKEN"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Values["api-key"] != "sk-demo-deepseek-key-1234567890" {
		t.Fatalf("api-key = %q", res.Values["api-key"])
	}
	if res.Values["mode"] != "openai" || res.Values["model"] != "deepseek-chat" {
		t.Fatalf("result = %+v", res.Values)
	}
}
