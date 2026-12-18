//go:build e2e

package e2e

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"github.com/ProjAnvil/coffer/internal/core"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func requireEnv(t *testing.T) (token, repo, binary string) {
	t.Helper()
	if os.Getenv("COFFER_E2E") != "1" {
		t.Skip("set COFFER_E2E=1 to run against a real vault")
	}
	token = os.Getenv("COFFER_TOKEN")
	if token == "" {
		token = os.Getenv("GITHUB_TOKEN")
	}
	if token == "" {
		t.Fatal("set COFFER_TOKEN (fine-grained PAT with Contents: read/write on the vault)")
	}
	repo = envOr("COFFER_VAULT_REPO", "ProjAnvil/coffer-vault")

	dir := t.TempDir()
	binary = filepath.Join(dir, "coffer")
	cmd := exec.Command("go", "build", "-o", binary, "./cmd/coffer")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, out)
	}
	return token, repo, binary
}

func cliEnv(t *testing.T, token, repo string, extra ...string) []string {
	t.Helper()
	home := t.TempDir()
	base := []string{
		"HOME=" + home,
		"COFFER_TOKEN=" + token,
		"GITHUB_TOKEN=",
		"COFFER_NO_TUI=1",
		"COFFER_REPO=" + repo,
	}
	return append(base, extra...)
}

func runCLI(t *testing.T, binary string, env []string, stdin string, args ...string) string {
	t.Helper()
	cmd := exec.Command(binary, args...)
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("coffer %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func apiGETRaw(t *testing.T, token, url string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, body
}

func apiGET(t *testing.T, token, url string, out any) {
	t.Helper()
	status, body := apiGETRaw(t, token, url)
	if status < 200 || status >= 300 {
		t.Fatalf("GET %s: %d %s", url, status, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		t.Fatal(err)
	}
}

func apiDELETE(t *testing.T, token, url, sha string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{
		"message": "e2e cleanup " + filepath.Base(url), "sha": sha, "branch": "main",
	})
	req, err := http.NewRequest(http.MethodDelete, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("DELETE %s: %d %s", url, resp.StatusCode, b)
	}
}

func headSHA(t *testing.T, token, repo string) string {
	t.Helper()
	var r struct {
		SHA string `json:"sha"`
	}
	apiGET(t, token, "https://api.github.com/repos/"+repo+"/commits/main", &r)
	if len(r.SHA) != 40 {
		t.Fatalf("bad commit sha %q", r.SHA)
	}
	return r.SHA
}

func remoteFile(t *testing.T, token, repo, path string) []byte {
	t.Helper()
	var f core.FileResponse
	apiGET(t, token, "https://api.github.com/repos/"+repo+"/contents/"+path, &f)
	// The Contents API "content" field is not binary-safe. Read the git blob.
	var blob core.BlobResponse
	apiGET(t, token, "https://api.github.com/repos/"+repo+"/git/blobs/"+f.SHA, &blob)
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(blob.Content, "\n", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestEndToEnd exercises init, encryption + upload, in-memory decryption and
// rotation against a real private GitHub vault.
func TestEndToEnd(t *testing.T) {
	token, repo, binary := requireEnv(t)
	parts := strings.SplitN(repo, "/", 2)
	if len(parts) != 2 {
		t.Fatalf("bad repo %q", repo)
	}
	env := cliEnv(t, token, repo)

	// 1. init: prompt-free vault address, generate PQ hybrid keypair.
	out := runCLI(t, binary, env, "", "init", "--repo", repo)
	if !strings.Contains(out, "recipient:") {
		t.Fatalf("init output = %q", out)
	}
	home := ""
	for _, e := range env {
		if strings.HasPrefix(e, "HOME=") {
			home = strings.TrimPrefix(e, "HOME=")
		}
	}
	idBytes, err := os.ReadFile(filepath.Join(home, ".config", "coffer", "identity"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(idBytes), "AGE-SECRET-KEY-PQ-1") {
		t.Fatal("identity is not a PQ hybrid key")
	}

	profile := envOr("COFFER_E2E_PROFILE", fmt.Sprintf("e2e-%d", time.Now().UnixNano()))
	key1 := "sk-e2e-first-key-1234567890"
	key2 := "sk-e2e-rotated-key-9876543210"

	// Clean up the 5 files this run created, so the test is repeatable.
	t.Cleanup(func() {
		paths := []string{
			profile + ".meta", profile + ".mode.coffer", profile + ".baseUrl.coffer",
			profile + ".api-key.coffer", profile + ".model.coffer",
		}
		for _, p := range paths {
			status, body := apiGETRaw(t, token, "https://api.github.com/repos/"+repo+"/contents/"+p)
			if status != 200 {
				continue
			}
			var f core.FileResponse
			if err := json.Unmarshal(body, &f); err != nil {
				continue
			}
			apiDELETE(t, token, "https://api.github.com/repos/"+repo+"/contents/"+p, f.SHA)
		}
	})

	// add must reject an existing profile (remote duplicate check).
	status, _ := apiGETRaw(t, token, "https://api.github.com/repos/"+repo+"/contents/"+profile+".meta")
	if status == 200 {
		t.Fatalf("profile %s already exists in vault; set COFFER_E2E_PROFILE to a fresh name", profile)
	}

	// 2. add: fill template, encrypt, upload 5 files.
	addEnv := append(append([]string{}, env...), "COFFER_API_KEY="+key1)
	stdin := strings.Join([]string{
		profile, "openai", "https://api.deepseek.com/v1", "deepseek-v4", "",
	}, "\n")
	runCLI(t, binary, addEnv, stdin, "add", "--template", "llm")

	meta := remoteFile(t, token, repo, profile+".meta")
	m, err := core.ParseMeta(meta, profile)
	if err != nil {
		t.Fatal(err)
	}
	if m.Template.ID != "llm" || len(m.Template.Fields) != 4 {
		t.Fatalf("meta = %+v", m)
	}
	for _, field := range m.Template.Fields {
		cipher := remoteFile(t, token, repo, core.Path(profile, field))
		if !strings.HasPrefix(string(cipher), "age-encryption.org/v1") {
			t.Fatalf("%s is not age ciphertext", field)
		}
		if strings.Contains(string(cipher), key1) {
			t.Fatalf("%s contains plaintext", field)
		}
	}

	// 3. Duplicate profile is rejected before any write.
	cmd := exec.Command(binary, "add", "--template", "llm")
	cmd.Env = append(os.Environ(), addEnv...)
	cmd.Stdin = strings.NewReader(profile + "\n")
	dup, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(dup), "already exists") {
		t.Fatalf("duplicate check failed: err=%v out=%s", err, dup)
	}

	commit := headSHA(t, token, repo)
	work := t.TempDir()
	cfgPath := filepath.Join(work, "coffer.yaml")
	if err := os.WriteFile(cfgPath, []byte(fmt.Sprintf(
		"profile: %s\nrepo: %s\ncommit: %s\n", profile, repo, commit)), 0600); err != nil {
		t.Fatal(err)
	}

	// 4. verify: CLI decrypts in memory and prints no values.
	verifyOut := runCLI(t, binary, env, "", "verify", "--config", cfgPath)
	if strings.Contains(verifyOut, key1) || strings.Contains(verifyOut, "deepseek-v4") {
		t.Fatalf("verify leaked values: %s", verifyOut)
	}
	if !strings.Contains(verifyOut, `"versions"`) {
		t.Fatalf("verify output = %s", verifyOut)
	}

	// 5. In-process SDK-style load: ciphertext -> age.Decrypt -> memory.
	ids, err := age.ParseIdentities(bytes.NewReader(idBytes))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &core.ProjectConfig{Profile: profile, Repo: repo, Commit: commit}
	res, err := core.Load(core.NewGitHubFetcher(&core.Config{
		Repo: repo, Branch: "main", Token: token,
	}, commit), ids, cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"mode": "openai", "baseUrl": "https://api.deepseek.com/v1",
		"api-key": key1, "model": "deepseek-v4",
	}
	for k, v := range want {
		if res.Values[k] != v {
			t.Fatalf("%s = %q, want %q", k, res.Values[k], v)
		}
		if res.Versions[k] != 1 {
			t.Fatalf("%s version = %d", k, res.Versions[k])
		}
	}

	// 6. set: rotate one field with old sha, version increments.
	setEnv := append(append([]string{}, env...), "COFFER_API_KEY="+key2)
	runCLI(t, binary, setEnv, "", "set", "--profile", profile, "--field", "api-key")
	commit2 := headSHA(t, token, repo)
	if commit2 == commit {
		t.Fatal("rotation did not create a new commit")
	}
	cfg.Commit = commit2
	res2, err := core.Load(core.NewGitHubFetcher(&core.Config{
		Repo: repo, Branch: "main", Token: token,
	}, commit2), ids, cfg, core.MinVersion{"api-key": 2})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Values["api-key"] != key2 || res2.Versions["api-key"] != 2 {
		t.Fatalf("rotation result = %+v", res2)
	}
	// Pinned old commit still reads the old value: no auto-follow.
	resOld, err := core.Load(core.NewGitHubFetcher(&core.Config{
		Repo: repo, Branch: "main", Token: token,
	}, commit), ids, &core.ProjectConfig{Profile: profile, Repo: repo, Commit: commit}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resOld.Values["api-key"] != key1 {
		t.Fatal("old commit pin changed value")
	}
	// Rollback floor rejects the old ciphertext.
	if _, err := core.Load(core.NewGitHubFetcher(&core.Config{
		Repo: repo, Branch: "main", Token: token,
	}, commit), ids, &core.ProjectConfig{Profile: profile, Repo: repo, Commit: commit},
		core.MinVersion{"api-key": 2}); err == nil {
		t.Fatal("expected version floor rejection")
	}
}
