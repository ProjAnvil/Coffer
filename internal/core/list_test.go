package core

import (
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestParseVaultName(t *testing.T) {
	cases := []struct {
		name    string
		profile string
		field   string
		kind    string
	}{
		{"deepseek-v4.meta", "deepseek-v4", "", "meta"},
		{"deepseek-v4.api-key.coffer", "deepseek-v4", "api-key", "kv"},
		{"deepseek-v4.baseUrl.coffer", "deepseek-v4", "baseUrl", "kv"},
		{"README.md", "", "", "other"},
		{"bad.name.meta", "", "", "other"},
		{"-.meta", "", "", "other"},
		{"deepseek-v4..coffer", "", "", "other"},
		{".coffer", "", "", "other"},
	}
	for _, c := range cases {
		vf := ParseVaultName(c.name)
		if vf.Profile != c.profile || vf.Field != c.field || vf.Kind != c.kind {
			t.Errorf("ParseVaultName(%q) = %+v, want profile=%q field=%q kind=%q",
				c.name, vf, c.profile, c.field, c.kind)
		}
	}
}

func TestListRemoteSortedAndSkipsDirectories(t *testing.T) {
	f := newFakeGitHub(t)
	f.seed("b.meta", []byte("bb"))
	f.seed("a.api-key.coffer", []byte("aa"))
	c := clientFor(f)

	entries, err := ListRemote(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].Name != "a.api-key.coffer" || entries[1].Name != "b.meta" {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].Size != 2 || entries[0].Type != "file" {
		t.Fatalf("entry = %+v", entries[0])
	}
	_, gets := f.snapshot()
	if len(gets) != 1 || gets[0] != "" {
		t.Fatalf("gets = %v", gets)
	}
}

func TestListRemoteEmptyVault(t *testing.T) {
	f := newFakeGitHub(t)
	entries, err := ListRemote(clientFor(f))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestListRemoteError(t *testing.T) {
	f := newFakeGitHub(t)
	f.status = http.StatusInternalServerError
	if _, err := ListRemote(clientFor(f)); err == nil {
		t.Fatal("want error")
	}
}

func TestSearchRemote(t *testing.T) {
	entries := []RemoteEntry{
		{Name: "deepseek-v4.api-key.coffer"},
		{Name: "deepseek-v4.meta"},
		{Name: "openai.api-key.coffer"},
	}
	got := SearchRemote(entries, regexp.MustCompile(`^deepseek-v4\.`))
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	got = SearchRemote(entries, regexp.MustCompile(`api-key`))
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	got = SearchRemote(entries, regexp.MustCompile(`nope`))
	if len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := SearchRemote(entries, nil); len(got) != 3 {
		t.Fatalf("nil regex returned %+v", got)
	}
}

func makeEntries(n int) []RemoteEntry {
	out := make([]RemoteEntry, n)
	for i := 0; i < n; i++ {
		out[i] = RemoteEntry{Name: "f" + itoa(i)}
	}
	return out
}

func TestPaginate(t *testing.T) {
	entries := makeEntries(45)

	p, err := Paginate(entries, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if p.Pages != 3 || p.Total != 45 || len(p.Items) != 20 || p.First() != 1 || p.Last() != 20 {
		t.Fatalf("page 1 = %+v", p)
	}

	p, err = Paginate(entries, 3, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Items) != 5 || p.First() != 41 || p.Last() != 45 {
		t.Fatalf("page 3 = %+v", p)
	}

	if _, err := Paginate(entries, 4, 20); err == nil || !strings.Contains(err.Error(), "out of range") {
		t.Fatalf("want out of range, got %v", err)
	}
	if _, err := Paginate(entries, 0, 20); err == nil {
		t.Fatal("want invalid page error")
	}

	all, err := Paginate(entries, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Items) != 45 || all.First() != 1 || all.Last() != 45 {
		t.Fatalf("all = %+v", all)
	}
	if _, err := Paginate(entries, 2, 0); err == nil {
		t.Fatal("want error for page > 1 with paging disabled")
	}

	empty, err := Paginate(nil, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if empty.Pages != 1 || empty.First() != 0 || empty.Last() != 0 {
		t.Fatalf("empty = %+v", empty)
	}
}
