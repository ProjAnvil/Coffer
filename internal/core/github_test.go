package core

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
)

func TestClientGetAndBytes(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed("deepseek-v4.meta", []byte(`{"schema_version":1}`))
	c := clientFor(f)

	resp, err := c.Get("deepseek-v4.meta", "main")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Encoding != "base64" {
		t.Fatalf("encoding = %q", resp.Encoding)
	}
	if len(resp.SHA) != 40 {
		t.Fatalf("sha = %q", resp.SHA)
	}
	b, err := resp.Bytes()
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"schema_version":1}` {
		t.Fatalf("content = %q", b)
	}
	if resp.SHA != f.blobSHA(b) {
		t.Fatal("sha is not the git blob sha of the decoded content")
	}
}

func TestClientGetNotFound(t *testing.T) {
	f := newFakeGitHub(t)
	_, err := clientFor(f).Get("missing.meta", "main")
	if err != ErrNotFound {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestClientGetServerError(t *testing.T) {
	f := newFakeGitHub(t)
	f.status = http.StatusInternalServerError
	_, err := clientFor(f).Get("x.meta", "main")
	if err == nil || err == ErrNotFound {
		t.Fatalf("want API error, got %v", err)
	}
	if !strings.Contains(err.Error(), "GitHub API 500") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestClientPutBody(t *testing.T) {
	f := newFakeGitHub(t)
	c := clientFor(f)
	content := []byte("ciphertext-bytes")
	if err := c.Put("p.api-key.coffer", "add p.api-key.coffer", "", content); err != nil {
		t.Fatal(err)
	}
	puts, _ := f.snapshot()
	if len(puts) != 1 {
		t.Fatalf("puts = %d", len(puts))
	}
	p := puts[0]
	if p.Path != "p.api-key.coffer" || p.Message != "add p.api-key.coffer" {
		t.Fatalf("unexpected put: %+v", p)
	}
	if p.Branch != "main" || p.SHA != "" {
		t.Fatalf("unexpected put: %+v", p)
	}
	if string(p.Content) != string(content) {
		t.Fatal("content mismatch")
	}
	if f.files[p.Path] == nil {
		t.Fatal("file not stored")
	}
}

func TestClientPutRequiresSHAOnUpdate(t *testing.T) {
	f := newFakeGitHub(t)
	c := clientFor(f)
	old := []byte("old")
	f.seed("p.api-key.coffer", old)

	if err := c.Put("p.api-key.coffer", "rotate", "", []byte("new")); err == nil {
		t.Fatal("expected 409 without sha")
	}
	if err := c.Put("p.api-key.coffer", "rotate", f.blobSHA(old), []byte("new")); err != nil {
		t.Fatal(err)
	}
	if string(f.files["p.api-key.coffer"]) != "new" {
		t.Fatal("update not applied")
	}
}

func TestFileResponseBytesRejectsBadEncoding(t *testing.T) {
	f := &FileResponse{Encoding: "none", Content: ""}
	if _, err := f.Bytes(); err == nil {
		t.Fatal("expected encoding error")
	}
	f = &FileResponse{Encoding: "base64", Content: "!!!"}
	if _, err := f.Bytes(); err == nil {
		t.Fatal("expected base64 error")
	}
	f = &FileResponse{Encoding: "base64", Content: base64.StdEncoding.EncodeToString([]byte("a\nb")) + "\n"}
	b, err := f.Bytes()
	if err != nil || string(b) != "a\nb" {
		t.Fatalf("b=%q err=%v", b, err)
	}
}

func TestGetBlobIsBinarySafe(t *testing.T) {
	f := newFakeGitHub(t)
	// Invalid UTF-8 payload, like the binary body of an age ciphertext.
	binary := []byte{0x00, 0xff, 0xfe, 0x80, 0x01, 0xc3, 0x28}
	f.seed("binary.coffer", binary)
	sha := f.blobSHA(binary)
	c := clientFor(f)
	got, err := c.GetBlob(sha)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(binary) {
		t.Fatalf("got %v, want %v", got, binary)
	}
	if _, err := c.GetBlob(strings.Repeat("0", 40)); err != ErrNotFound {
		t.Fatalf("err = %v", err)
	}
	fileBytes, err := c.GetFileBytes("binary.coffer", "main")
	if err != nil {
		t.Fatal(err)
	}
	if string(fileBytes) != string(binary) {
		t.Fatal("GetFileBytes corrupted binary content")
	}
}

func TestRawURL(t *testing.T) {
	c := NewClient(&Config{Repo: "ProjAnvil/coffer-vault", Branch: "main"})
	want := "https://raw.githubusercontent.com/ProjAnvil/coffer-vault/abc123/p.api-key.coffer"
	if got := c.RawURL("abc123", "p.api-key.coffer"); got != want {
		t.Fatalf("got %s", got)
	}
	c.RawBase = "https://cdn.example"
	if got := c.RawURL("abc123", "p.api-key.coffer"); got != "https://cdn.example/ProjAnvil/coffer-vault/abc123/p.api-key.coffer" {
		t.Fatalf("got %s", got)
	}
}

func TestClientSendsAuthHeaders(t *testing.T) {
	var gotAuth, gotVersion, gotAccept string
	srv := newRecordingServer(t, func(r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotVersion = r.Header.Get("X-GitHub-Api-Version")
		gotAccept = r.Header.Get("Accept")
	})
	c := clientFor(&fakeGitHub{BaseURL: srv.URL})
	if err := c.Put("x.meta", "m", "", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer test-token" || gotVersion != "2026-03-10" {
		t.Fatalf("headers: auth=%q version=%q", gotAuth, gotVersion)
	}
	if gotAccept != "application/vnd.github+json" {
		t.Fatalf("accept = %q", gotAccept)
	}
}
