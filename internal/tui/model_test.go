package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestNew(t *testing.T) {
	m := New("add")
	if m.start != "add" {
		t.Fatalf("start = %q", m.start)
	}
	if m.list.Title != "Coffer" {
		t.Fatalf("title = %q", m.list.Title)
	}
	if got := len(m.list.Items()); got != 3 {
		t.Fatalf("items = %d", got)
	}
	if m.Init() != nil {
		t.Fatal("Init must not start IO")
	}
}

func TestUpdateWindowSizeAndKeys(t *testing.T) {
	m := New("")
	next, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if cmd != nil {
		t.Fatal("window size must not spawn a command")
	}
	m = next.(Model)

	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.choice != "init" {
		t.Fatalf("choice = %q", m.choice)
	}
	if !strings.Contains(m.View(), "selected: init") {
		t.Fatal("view must show selection")
	}
	if strings.Contains(m.View(), "start:") {
		t.Fatal("no start state expected")
	}

	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if cmd == nil {
		t.Fatal("ctrl+c must return tea.Quit")
	}
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if cmd == nil {
		t.Fatal("q must return tea.Quit")
	}
}

func TestViewNeverRendersValues(t *testing.T) {
	m := New("set")
	v := m.View()
	if !strings.Contains(v, "start: set") || !strings.Contains(v, "q quit") {
		t.Fatalf("view = %q", v)
	}
	for _, secret := range []string{"sk-", "api-key:", "value"} {
		if strings.Contains(v, secret) {
			t.Fatalf("view leaked %q", secret)
		}
	}
}
