package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirAndPaths(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	d, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(d, "/.config/coffer") {
		t.Fatalf("dir = %s", d)
	}
	for _, fn := range []func() (string, error){IdentityPath, RecipientPath, ConfigPath} {
		p, err := fn()
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Dir(p) != d {
			t.Fatalf("path %s outside %s", p, d)
		}
	}
}

func TestLoadConfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_TOKEN", "t-123")
	t.Setenv("GITHUB_TOKEN", "")
	d, _ := Dir()
	if err := os.MkdirAll(d, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ConfigPathForTest(t, d), []byte("repo: ProjAnvil/coffer-vault\nbranch: dev\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Repo != "ProjAnvil/coffer-vault" || c.Branch != "dev" || c.Token != "t-123" {
		t.Fatalf("config = %+v", c)
	}
}

func ConfigPathForTest(t *testing.T, d string) string {
	t.Helper()
	return filepath.Join(d, "config.yaml")
}

func TestLoadConfigDefaultsAndFallbackToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("COFFER_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "gh-456")
	d, _ := Dir()
	_ = os.MkdirAll(d, 0700)
	_ = os.WriteFile(filepath.Join(d, "config.yaml"), []byte("repo: o/r\n"), 0600)
	c, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.Branch != "main" || c.Token != "gh-456" {
		t.Fatalf("config = %+v", c)
	}
}

func TestLoadConfigErrors(t *testing.T) {
	t.Run("missing file", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("COFFER_TOKEN", "x")
		_, err := LoadConfig()
		if err == nil || !strings.Contains(err.Error(), "coffer init") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("bad yaml", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("COFFER_TOKEN", "x")
		d, _ := Dir()
		_ = os.MkdirAll(d, 0700)
		_ = os.WriteFile(filepath.Join(d, "config.yaml"), []byte("repo: [\n"), 0600)
		if _, err := LoadConfig(); err == nil {
			t.Fatal("expected parse error")
		}
	})
	t.Run("bad repo", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("COFFER_TOKEN", "x")
		d, _ := Dir()
		_ = os.MkdirAll(d, 0700)
		_ = os.WriteFile(filepath.Join(d, "config.yaml"), []byte("repo: bad\n"), 0600)
		if _, err := LoadConfig(); err == nil {
			t.Fatal("expected repo error")
		}
	})
	t.Run("no token", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("COFFER_TOKEN", "")
		t.Setenv("GITHUB_TOKEN", "")
		d, _ := Dir()
		_ = os.MkdirAll(d, 0700)
		_ = os.WriteFile(filepath.Join(d, "config.yaml"), []byte("repo: o/r\n"), 0600)
		if _, err := LoadConfig(); err == nil {
			t.Fatal("expected token error")
		}
	})
}

func TestNewClientSplitsRepo(t *testing.T) {
	c := NewClient(&Config{Repo: "ProjAnvil/vault", Branch: "release", Token: "t"})
	if c.Owner != "ProjAnvil" || c.Repo != "vault" || c.Branch != "release" || c.Token != "t" {
		t.Fatalf("client = %+v", c)
	}
	if c.HTTP == nil {
		t.Fatal("nil http client")
	}
}
