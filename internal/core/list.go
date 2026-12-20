package core

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// RemoteEntry is one entry from the GitHub Contents API directory listing.
type RemoteEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
	SHA  string `json:"sha"`
	Size int    `json:"size"`
	Type string `json:"type"`
}

// VaultFile is one parsed vault file name.
type VaultFile struct {
	Name    string
	Profile string
	Field   string
	Kind    string // "meta", "kv", or "other"
}

// ParseVaultName parses ${profile}.meta or ${profile}.${field}.coffer.
// Unknown names return Kind "other".
func ParseVaultName(name string) VaultFile {
	vf := VaultFile{Name: name, Kind: "other"}
	if strings.HasSuffix(name, ".meta") {
		p := strings.TrimSuffix(name, ".meta")
		if ValidateProfile(p) == nil {
			vf.Profile = p
			vf.Kind = "meta"
		}
		return vf
	}
	if strings.HasSuffix(name, ".coffer") {
		base := strings.TrimSuffix(name, ".coffer")
		i := strings.Index(base, ".")
		if i <= 0 {
			return vf
		}
		p, f := base[:i], base[i+1:]
		if ValidateProfile(p) == nil && ValidateField(f) == nil {
			vf.Profile = p
			vf.Field = f
			vf.Kind = "kv"
		}
	}
	return vf
}

// ListRemote lists files on the remote branch, sorted by name.
// An absent or empty vault returns an empty list.
func ListRemote(c *Client) ([]RemoteEntry, error) {
	entries, err := c.List("", c.Branch)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]RemoteEntry, 0, len(entries))
	for _, e := range entries {
		if e.Type != "" && e.Type != "file" {
			continue
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SearchRemote returns entries whose name matches re.
func SearchRemote(entries []RemoteEntry, re *regexp.Regexp) []RemoteEntry {
	if re == nil {
		return entries
	}
	out := make([]RemoteEntry, 0, len(entries))
	for _, e := range entries {
		if re.MatchString(e.Name) {
			out = append(out, e)
		}
	}
	return out
}

// Page is a window into a sorted entry list.
type Page struct {
	Items []RemoteEntry
	Page  int
	Pages int
	Size  int
	Total int
}

// First is the 1-based index of the first item on the page.
func (p Page) First() int {
	if len(p.Items) == 0 {
		return 0
	}
	return (p.Page-1)*p.Size + 1
}

// Last is the 1-based index of the last item on the page.
func (p Page) Last() int {
	if len(p.Items) == 0 {
		return 0
	}
	return p.First() + len(p.Items) - 1
}

// Paginate slices entries into a 1-based page. size <= 0 disables paging and
// requires page == 1.
func Paginate(entries []RemoteEntry, page, size int) (Page, error) {
	total := len(entries)
	if page < 1 {
		return Page{}, fmt.Errorf("invalid page %d: want >= 1", page)
	}
	if size <= 0 {
		if page != 1 {
			return Page{}, fmt.Errorf("invalid page %d: paging disabled", page)
		}
		return Page{Items: entries, Page: 1, Pages: 1, Size: total, Total: total}, nil
	}
	pages := (total + size - 1) / size
	if pages == 0 {
		pages = 1
	}
	if page > pages {
		return Page{}, fmt.Errorf("page %d out of range 1..%d", page, pages)
	}
	start := (page - 1) * size
	end := start + size
	if end > total {
		end = total
	}
	return Page{Items: entries[start:end], Page: page, Pages: pages, Size: size, Total: total}, nil
}
