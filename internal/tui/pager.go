package tui

import (
	"bytes"
	"fmt"
	"strings"
	"text/tabwriter"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// Row is one vault file entry shown by the pager.
type Row struct {
	Profile string
	Field   string
	Kind    string
	Size    int
	Name    string
}

// Pager is the interactive list and search view. Left and right flip pages.
// Typing filters rows by a case-insensitive substring of Name.
type Pager struct {
	title  string
	rows   []Row
	query  string
	page   int
	size   int
	width  int
	height int
}

// NewPager builds a pager. A pageSize <= 0 shows all rows on one page.
func NewPager(title string, rows []Row, pageSize int) Pager {
	return Pager{title: title, rows: rows, page: 1, size: pageSize}
}

// Init implements tea.Model.
func (p Pager) Init() tea.Cmd { return nil }

func (p Pager) filtered() []Row {
	q := strings.ToLower(p.query)
	if q == "" {
		return p.rows
	}
	out := make([]Row, 0, len(p.rows))
	for _, r := range p.rows {
		if strings.Contains(strings.ToLower(r.Name), q) {
			out = append(out, r)
		}
	}
	return out
}

func (p Pager) pageSize() int {
	if p.size <= 0 {
		n := len(p.rows)
		if n == 0 {
			n = 1
		}
		return n
	}
	size := p.size
	if p.height > 0 {
		max := p.height - 8
		if max < 1 {
			max = 1
		}
		if max < size {
			size = max
		}
	}
	return size
}

func (p Pager) pages(total int) int {
	size := p.pageSize()
	n := (total + size - 1) / size
	if n < 1 {
		n = 1
	}
	return n
}

func (p Pager) clampedPage(total int) int {
	page := p.page
	if page < 1 {
		page = 1
	}
	if last := p.pages(total); page > last {
		page = last
	}
	return page
}

// Update implements tea.Model.
func (p Pager) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
		p.page = p.clampedPage(len(p.filtered()))
		return p, nil
	case tea.KeyMsg:
		switch msg.String() {
		case "ctrl+c":
			return p, tea.Quit
		case "left", "pgup":
			p.page--
		case "right", "pgdown":
			p.page++
		case "backspace", "ctrl+h":
			if r := []rune(p.query); len(r) > 0 {
				p.query = string(r[:len(r)-1])
				p.page = 1
			}
		case "esc", "ctrl+u":
			p.query = ""
			p.page = 1
		default:
			if msg.Type == tea.KeyRunes && !msg.Alt {
				p.query += string(msg.Runes)
				p.page = 1
			}
		}
		p.page = p.clampedPage(len(p.filtered()))
	}
	return p, nil
}

// View implements tea.Model.
func (p Pager) View() string {
	rows := p.filtered()
	size := p.pageSize()
	page := p.clampedPage(len(rows))
	start := (page - 1) * size
	end := start + size
	if end > len(rows) {
		end = len(rows)
	}

	var b bytes.Buffer
	b.WriteString(lipgloss.NewStyle().Bold(true).Render(p.title))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "filter: %s\n\n", p.query)
	if len(rows) == 0 {
		b.WriteString("no matching key files\n")
	} else {
		tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
		fmt.Fprintln(tw, "PROFILE\tFIELD\tKIND\tSIZE\tNAME")
		for _, r := range rows[start:end] {
			profile, field := r.Profile, r.Field
			if profile == "" {
				profile = "-"
			}
			if field == "" {
				field = "-"
			}
			fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%s\n", profile, field, r.Kind, r.Size, r.Name)
		}
		_ = tw.Flush()
	}
	fmt.Fprintf(&b, "\npage %d/%d, %d of %d entries\n", page, p.pages(len(rows)), len(rows), len(p.rows))
	b.WriteString("left/right page  type to filter  backspace delete  esc clear  ctrl+c quit\n")
	return b.String()
}

// RunPager starts the interactive pager with alt screen.
func RunPager(title string, rows []Row, pageSize int) error {
	_, err := tea.NewProgram(NewPager(title, rows, pageSize), tea.WithAltScreen()).Run()
	return err
}
