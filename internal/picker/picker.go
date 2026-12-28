// Package picker is the interactive connection picker shown by plain `dbx`.
package picker

import (
	"errors"
	"os"
	"strings"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

// Item is one connection in the picker.
type Item struct {
	Alias, Family, FirstHost string
	Tags                     []string
}

// ErrCancelled means the user left the picker without choosing.
var ErrCancelled = errors.New("cancelled")

func (i Item) Title() string { return i.Alias }
func (i Item) Description() string {
	d := i.Family + " · " + i.FirstHost
	if len(i.Tags) > 0 {
		d += " · " + strings.Join(i.Tags, ", ")
	}
	return d
}
func (i Item) FilterValue() string {
	return strings.Join(append([]string{i.Alias, i.Family, i.FirstHost}, i.Tags...), " ")
}

type model struct {
	list      list.Model
	chosen    string
	cancelled bool
}

func newModel(items []Item) model {
	li := make([]list.Item, len(items))
	for i, it := range items {
		li[i] = it
	}
	l := list.New(li, list.NewDefaultDelegate(), 80, 20)
	l.Title = "dbx: pick a connection"
	l.DisableQuitKeybindings() // the model handles quitting itself
	return model{list: l}
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyPressMsg:
		key := msg.String()
		if key == "ctrl+c" {
			m.cancelled = true
			return m, tea.Quit
		}
		filtering := m.list.FilterState() == list.Filtering
		switch {
		case key == "enter":
			// While typing a filter, Enter picks the highlighted match.
			if sel, ok := m.list.SelectedItem().(Item); ok {
				m.chosen = sel.Alias
				return m, tea.Quit
			}
			if !filtering {
				return m, nil
			}
		case key == "esc" && m.list.FilterState() == list.Unfiltered:
			m.cancelled = true
			return m, tea.Quit
		case key == "q" && !filtering:
			m.cancelled = true
			return m, tea.Quit
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m model) View() tea.View {
	v := tea.NewView(m.list.View())
	v.AltScreen = true
	return v
}

// Pick shows the picker on tty and returns the chosen alias, or
// ErrCancelled. It returns after the terminal is restored. items must not be
// empty.
func Pick(items []Item, tty *os.File) (string, error) {
	p := tea.NewProgram(newModel(items), tea.WithInput(tty), tea.WithOutput(tty))
	final, err := p.Run()
	if err != nil {
		return "", err
	}
	m := final.(model)
	if m.cancelled || m.chosen == "" {
		return "", ErrCancelled
	}
	return m.chosen, nil
}
