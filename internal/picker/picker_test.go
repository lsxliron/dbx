package picker

import (
	"testing"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
)

var items = []Item{
	{Alias: "analytics", Family: "clickhouse", FirstHost: "ch.internal:9000"},
	{Alias: "localdev", Family: "postgres", FirstHost: "localhost:5432"},
	{Alias: "mydb1", Family: "postgres", FirstHost: "localhost:5432", Tags: []string{"dev", "test"}},
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// send delivers msg and runs the resulting commands (filtering is
// asynchronous), feeding their messages back. It reports whether the program
// quit.
func send(m model, msg tea.Msg) (model, bool) {
	queue := []tea.Msg{msg}
	quit := false
	for len(queue) > 0 {
		msg, queue = queue[0], queue[1:]
		next, cmd := m.Update(msg)
		m = next.(model)
		queue = append(queue, run(cmd, &quit)...)
	}
	return m, quit
}

// run executes cmd and keeps only the messages the model needs: filter
// results and quit. Commands that don't return promptly (cursor blink, status
// timers) are dropped.
func run(cmd tea.Cmd, quit *bool) []tea.Msg {
	if cmd == nil {
		return nil
	}
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	var msg tea.Msg
	select {
	case msg = <-ch:
	case <-time.After(50 * time.Millisecond):
		return nil
	}
	switch msg := msg.(type) {
	case tea.QuitMsg:
		*quit = true
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range msg {
			out = append(out, run(c, quit)...)
		}
		return out
	case list.FilterMatchesMsg:
		return []tea.Msg{msg}
	}
	return nil
}

func typed(m model, keys ...string) (model, bool) {
	var quit bool
	for _, k := range keys {
		m, quit = send(m, key(k))
		if quit {
			return m, true
		}
	}
	return m, false
}

func TestEnterOnSecondItem(t *testing.T) {
	m, quit := typed(newModel(items), "down", "enter")
	if !quit || m.chosen != "localdev" || m.cancelled {
		t.Errorf("chosen %q quit %v cancelled %v", m.chosen, quit, m.cancelled)
	}
}

func TestCancel(t *testing.T) {
	for _, k := range []string{"esc", "ctrl+c", "q"} {
		m, quit := typed(newModel(items), k)
		if !quit || !m.cancelled || m.chosen != "" {
			t.Errorf("%s: quit %v cancelled %v", k, quit, m.cancelled)
		}
	}
}

func TestFilter(t *testing.T) {
	m, quit := typed(newModel(items), "/", "m", "y", "q")
	if quit {
		t.Fatal("q quit while filtering")
	}
	if got := m.list.FilterValue(); got != "myq" {
		t.Errorf("filter = %q", got)
	}
	m, _ = send(m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	if got := m.list.FilterValue(); got != "my" {
		t.Errorf("filter after backspace = %q", got)
	}
	if n := len(m.list.VisibleItems()); n != 1 {
		t.Errorf("visible = %d, want 1", n)
	}
	m, quit = send(m, key("enter"))
	if !quit || m.chosen != "mydb1" {
		t.Errorf("enter while filtering: chosen %q quit %v", m.chosen, quit)
	}
}

func TestItemText(t *testing.T) {
	if d := items[2].Description(); d != "postgres · localhost:5432 · dev, test" {
		t.Errorf("Description = %q", d)
	}
	if items[0].Title() != "analytics" || items[2].FilterValue() != "mydb1 postgres localhost:5432 dev test" {
		t.Error("Title/FilterValue")
	}
	if v := newModel(items).View(); !v.AltScreen || v.Content == "" {
		t.Error("View")
	}
}
