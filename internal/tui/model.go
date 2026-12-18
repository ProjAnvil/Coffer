package tui

import (
	"fmt"

	"github.com/charmbracelet/bubbles/list"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type item struct {
	title string
	desc  string
}

func (i item) Title() string       { return i.title }
func (i item) Description() string { return i.desc }
func (i item) FilterValue() string { return i.title }

// Model is the root TUI model.
type Model struct {
	list   list.Model
	start  string
	choice string
}

// New builds the root model. start names the state reached from CLI flags.
func New(start string) Model {
	items := []list.Item{
		item{"init", "create Coffer keypair and local config"},
		item{"add", "fill a profile, encrypt, upload"},
		item{"set", "rotate one field value"},
	}
	l := list.New(items, list.NewDefaultDelegate(), 40, 12)
	l.Title = "Coffer"
	return Model{list: l, start: start}
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "enter":
			if i, ok := m.list.SelectedItem().(item); ok {
				m.choice = i.title
			}
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

// View implements tea.Model. Never render secret values here.
func (m Model) View() string {
	title := lipgloss.NewStyle().Bold(true).Render("Coffer")
	body := m.list.View()
	if m.start != "" {
		body += fmt.Sprintf("\nstart: %s", m.start)
	}
	if m.choice != "" {
		// TODO: route to the init/add/set form models (tea.Cmd for remote IO).
		body += fmt.Sprintf("\nselected: %s (form pending)", m.choice)
	}
	return title + "\n" + body + "\nq quit"
}

// Run starts the bubbletea program with alt screen.
func Run(start string) error {
	_, err := tea.NewProgram(New(start), tea.WithAltScreen()).Run()
	return err
}
