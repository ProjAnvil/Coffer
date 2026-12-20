package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func testRows() []Row {
	return []Row{
		{Profile: "deepseek-v4", Field: "api-key", Kind: "kv", Size: 412, Name: "deepseek-v4.api-key.coffer"},
		{Profile: "deepseek-v4", Field: "baseUrl", Kind: "kv", Size: 300, Name: "deepseek-v4.baseUrl.coffer"},
		{Profile: "deepseek-v4", Field: "meta", Kind: "meta", Size: 138, Name: "deepseek-v4.meta"},
		{Profile: "qwen", Field: "api-key", Kind: "kv", Size: 99, Name: "qwen.api-key.coffer"},
		{Profile: "qwen", Kind: "other", Size: 7, Name: "notes.txt"},
	}
}

func key(t tea.KeyType) tea.KeyMsg { return tea.KeyMsg{Type: t} }

func runes(s string) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestPagerNew(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 2)
	if p.title != "Coffer list" || len(p.rows) != 5 || p.page != 1 {
		t.Fatalf("pager = %+v", p)
	}
	if p.Init() != nil {
		t.Fatal("Init must not start IO")
	}
}

func TestPagerFlipPages(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 2)
	if v := p.View(); !strings.Contains(v, "page 1/3") || !strings.Contains(v, "deepseek-v4.api-key.coffer") {
		t.Fatalf("page 1 view:\n%s", v)
	}
	if strings.Contains(p.View(), "notes.txt") {
		t.Fatal("page 1 must not show page 3 rows")
	}

	next, _ := p.Update(key(tea.KeyRight))
	p = next.(Pager)
	if v := p.View(); !strings.Contains(v, "page 2/3") {
		t.Fatalf("page 2 view:\n%s", v)
	}
	next, _ = p.Update(key(tea.KeyRight))
	p = next.(Pager)
	next, _ = p.Update(key(tea.KeyRight))
	p = next.(Pager)
	if p.page != 3 || !strings.Contains(p.View(), "notes.txt") {
		t.Fatalf("page must clamp at last, page=%d", p.page)
	}
	next, _ = p.Update(key(tea.KeyLeft))
	p = next.(Pager)
	if p.page != 2 {
		t.Fatalf("page = %d", p.page)
	}
	next, _ = p.Update(key(tea.KeyLeft))
	p = next.(Pager)
	next, _ = p.Update(key(tea.KeyLeft))
	p = next.(Pager)
	if p.page != 1 {
		t.Fatalf("page must clamp at 1, page=%d", p.page)
	}
	next, _ = p.Update(key(tea.KeyPgDown))
	p = next.(Pager)
	if p.page != 2 {
		t.Fatalf("pgdn page = %d", p.page)
	}
	next, _ = p.Update(key(tea.KeyPgUp))
	p = next.(Pager)
	if p.page != 1 {
		t.Fatalf("pgup page = %d", p.page)
	}
}

func TestPagerFilterByName(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 2)
	next, _ := p.Update(key(tea.KeyRight))
	p = next.(Pager)

	// 'q' is a filter character, not quit.
	next, _ = p.Update(runes("qwen"))
	p = next.(Pager)
	if p.query != "qwen" || p.page != 1 {
		t.Fatalf("query=%q page=%d", p.query, p.page)
	}
	v := p.View()
	if !strings.Contains(v, "filter: qwen") || !strings.Contains(v, "1 of 5 entries") {
		t.Fatalf("view:\n%s", v)
	}
	if strings.Contains(v, "deepseek-v4") {
		t.Fatalf("filter leaked non-matching rows:\n%s", v)
	}

	next, _ = p.Update(runes("ZZZ"))
	p = next.(Pager)
	if !strings.Contains(p.View(), "no matching key files") {
		t.Fatalf("view:\n%s", p.View())
	}

	for i := 0; i < 3; i++ {
		next, _ = p.Update(key(tea.KeyBackspace))
		p = next.(Pager)
	}
	if p.query != "qwen" || !strings.Contains(p.View(), "1 of 5 entries") {
		t.Fatalf("query=%q view:\n%s", p.query, p.View())
	}

	next, _ = p.Update(key(tea.KeyEsc))
	p = next.(Pager)
	if p.query != "" || !strings.Contains(p.View(), "5 of 5 entries") {
		t.Fatalf("esc query=%q view:\n%s", p.query, p.View())
	}
	next, _ = p.Update(runes("api"))
	p = next.(Pager)
	next, _ = p.Update(key(tea.KeyCtrlU))
	p = next.(Pager)
	if p.query != "" {
		t.Fatalf("ctrl+u query=%q", p.query)
	}
}

func TestPagerWindowSizeCapsPage(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 20)
	next, _ := p.Update(tea.WindowSizeMsg{Width: 100, Height: 10})
	p = next.(Pager)
	if got := p.pageSize(); got != 2 {
		t.Fatalf("pageSize = %d", got)
	}
	if !strings.Contains(p.View(), "page 1/3") {
		t.Fatalf("view:\n%s", p.View())
	}
	next, _ = p.Update(tea.WindowSizeMsg{Width: 100, Height: 3})
	p = next.(Pager)
	if got := p.pageSize(); got != 1 {
		t.Fatalf("min pageSize = %d", got)
	}
}

func TestPagerAllAndEmpty(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 0)
	v := p.View()
	if !strings.Contains(v, "5 of 5 entries") || strings.Contains(v, "page 1/") == false {
		t.Fatalf("view:\n%s", v)
	}
	next, _ := p.Update(key(tea.KeyRight))
	p = next.(Pager)
	if p.page != 1 {
		t.Fatalf("page = %d", p.page)
	}

	empty := NewPager("Coffer list", nil, 20)
	if !strings.Contains(empty.View(), "no matching key files") {
		t.Fatalf("view:\n%s", empty.View())
	}
	if got := empty.pages(0); got != 1 {
		t.Fatalf("empty pages = %d", got)
	}
}

func TestPagerQuit(t *testing.T) {
	p := NewPager("Coffer list", testRows(), 2)
	_, cmd := p.Update(key(tea.KeyCtrlC))
	if cmd == nil {
		t.Fatal("ctrl+c must return tea.Quit")
	}
	_, cmd = p.Update(key(tea.KeyRunes))
	if cmd != nil {
		t.Fatal("plain runes must not quit")
	}
}
