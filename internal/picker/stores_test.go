package picker

import (
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/lsxliron/dbx/internal/logging"
)

var stores = []Store{
	{Name: "myPass", Kind: "pass", Config: "[secretStore.myPass]\nkind = \"pass\"\n"},
	{Name: "myVault", Kind: "vault", Config: "[secretStore.myVault]\nkind = \"vault\"\nurl = \"http://localhost:1234\"\nmountPath = \"secret\"\n"},
	{Name: "teamVault", Kind: "vault"},
}

func withStores() model {
	m := sized(newModel(items), 100, 30)
	m.stores = stores
	return m
}

// shownNames is the first column of every visible row, in order.
func shownNames(m model) []string {
	var names []string
	for _, idx := range m.matches {
		names = append(names, m.rowCells(idx)[0])
	}
	return names
}

func TestStoresPage(t *testing.T) {
	m, _ := press(withStores(), "tab")
	if m.page != storePage {
		t.Fatal("tab didn't show the stores page")
	}
	text := logging.StripANSI(m.View().Content)
	for _, want := range []string{"NAME", "KIND", "myPass", "pass", "myVault", "vault", "teamVault", "Press / to search name or kind", "tab databases", "y view config"} {
		if !strings.Contains(text, want) {
			t.Errorf("stores page lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"FAMILY", "analytics", "enter select", "tab stores"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("stores page shows %q:\n%s", unwanted, text)
		}
	}
	// The top border names both pages; every box line still spans the width.
	for _, l := range tableLines(m) {
		if w := ansi.StringWidth(l); w != 100 {
			t.Errorf("box line is %d wide: %q", w, logging.StripANSI(l))
		}
	}
	top := logging.StripANSI(tableLines(m)[0])
	if !strings.HasPrefix(top, "╭─ Databases ─ Secret stores ─") {
		t.Errorf("top border = %q", top)
	}
	// The shown page's name is highlighted, the other isn't.
	if raw := tableLines(m)[0]; !strings.Contains(raw, tabActiveStyle.Render(" Secret stores ")) || !strings.Contains(raw, tabStyle.Render(" Databases ")) {
		t.Errorf("tabs aren't styled by page: %q", raw)
	}

	// Tab goes back; Shift-Tab toggles too.
	m, _ = press(m, "tab")
	if m.page != dbPage || !strings.Contains(logging.StripANSI(m.View().Content), "FAMILY") {
		t.Error("tab didn't show the databases page")
	}
	m, _ = press(m, "shift+tab")
	if m.page != storePage {
		t.Error("shift+tab didn't show the stores page")
	}
	m, _ = press(m, "shift+tab")
	if m.page != dbPage {
		t.Error("shift+tab didn't show the databases page")
	}
	// d and s are no longer page keys.
	m, _ = press(m, "s", "d")
	if m.page != dbPage {
		t.Error("s or d changed page")
	}
}

func TestPagesKeepTheirState(t *testing.T) {
	// Filter and move on the databases page.
	m, _ := press(withStores(), "/")
	m = typeText(m, "postgres")
	m, _ = press(m, "enter", "j") // localdev, mydb1; on mydb1
	if got := shownNames(m); strings.Join(got, ",") != "localdev,mydb1" || m.cursor != 1 {
		t.Fatalf("databases: %v, cursor %d", got, m.cursor)
	}

	// The stores page starts unfiltered at the top.
	m, _ = press(m, "tab")
	if got := shownNames(m); strings.Join(got, ",") != "myPass,myVault,teamVault" || m.cursor != 0 || m.query != "" {
		t.Fatalf("stores: %v, cursor %d, query %q", got, m.cursor, m.query)
	}
	m, _ = press(m, "/")
	m = typeText(m, "VAULT") // name or kind, any case
	m, _ = press(m, "enter", "j")
	if got := shownNames(m); strings.Join(got, ",") != "myVault,teamVault" || m.cursor != 1 {
		t.Fatalf("stores filtered: %v, cursor %d", got, m.cursor)
	}

	// Each page comes back as it was left.
	m, _ = press(m, "tab")
	if got := shownNames(m); strings.Join(got, ",") != "localdev,mydb1" || m.cursor != 1 || m.query != "postgres" {
		t.Errorf("databases again: %v, cursor %d, query %q", got, m.cursor, m.query)
	}
	m, _ = press(m, "tab")
	if got := shownNames(m); strings.Join(got, ",") != "myVault,teamVault" || m.cursor != 1 || m.query != "VAULT" {
		t.Errorf("stores again: %v, cursor %d, query %q", got, m.cursor, m.query)
	}
	// Esc clears only this page's filter.
	m, _ = press(m, "esc", "tab")
	if m.query != "postgres" {
		t.Errorf("esc on stores cleared the databases filter: %q", m.query)
	}

	// While typing in the box, Tab does nothing: it isn't typed and doesn't
	// switch pages.
	m, _ = press(withStores(), "/", "d", "tab", "s")
	if m.page != dbPage || m.query != "ds" || !m.searching {
		t.Errorf("typing: page %d, query %q, searching %v", m.page, m.query, m.searching)
	}
}

func TestStoreConfigPopup(t *testing.T) {
	for _, key := range []string{"y", "enter"} {
		m, _ := press(withStores(), "tab", "j", key) // myVault
		if !m.viewing {
			t.Fatalf("%s didn't open the popup", key)
		}
		text := logging.StripANSI(m.View().Content)
		for _, want := range []string{"myVault (read-only)", "[secretStore.myVault]", `kind = "vault"`, `mountPath = "secret"`} {
			if !strings.Contains(text, want) {
				t.Errorf("%s: popup lacks %q:\n%s", key, want, text)
			}
		}
		// Enter on a store doesn't pick anything.
		if m.chosen != "" {
			t.Errorf("%s chose %q", key, m.chosen)
		}
		// Tab doesn't switch pages while the popup is open.
		m, _ = press(m, "tab")
		if m.page != storePage || !m.viewing {
			t.Errorf("%s: tab in the popup: page %d viewing %v", key, m.page, m.viewing)
		}
		m, _ = press(m, "esc")
		if m.viewing || m.page != storePage || m.cursor != 1 {
			t.Errorf("%s: after esc: viewing %v page %d cursor %d", key, m.viewing, m.page, m.cursor)
		}
	}
	// A store without config text says so.
	m, _ := press(withStores(), "tab", "j", "j", "y")
	if text := logging.StripANSI(m.View().Content); !strings.Contains(text, "teamVault (read-only)") || !strings.Contains(text, "the config isn't available") {
		t.Errorf("missing config:\n%s", text)
	}
}

func TestNoStores(t *testing.T) {
	m, _ := press(sized(newModel(items), 100, 30), "tab")
	text := logging.StripANSI(m.View().Content)
	if !strings.Contains(text, "no secret stores configured") || strings.Contains(text, "no matches") {
		t.Errorf("empty stores page:\n%s", text)
	}
	// y and Enter do nothing; q still quits.
	m, _ = press(m, "y", "enter")
	if m.viewing || m.chosen != "" {
		t.Errorf("viewing %v chosen %q", m.viewing, m.chosen)
	}
	if _, quit := press(m, "q"); !quit {
		t.Error("q didn't quit")
	}
	// A filter that matches nothing is "no matches".
	m, _ = press(withStores(), "tab", "/")
	m = typeText(m, "zzz")
	if text := logging.StripANSI(m.View().Content); !strings.Contains(text, "no matches") {
		t.Errorf("no matches:\n%s", text)
	}
}

// TestHelpLinesStyleKeys checks the search placeholder and the page hint
// show their keys in the shortcut key colour, with no "Search:" prefix
// before the placeholder.
func TestHelpLinesStyleKeys(t *testing.T) {
	for _, keys := range [][]string{{}, {"tab"}} {
		m, _ := press(withStores(), keys...)
		raw := m.View().Content
		for _, want := range []string{
			dimStyle.Render("Press ") + keyStyle.Render("/"),
			dimStyle.Render("Use ") + keyStyle.Render("tab"),
		} {
			if !strings.Contains(raw, want) {
				t.Errorf("keys %v: lacks %q", keys, want)
			}
		}
		if strings.Contains(logging.StripANSI(raw), "Search: Press") || strings.Contains(logging.StripANSI(raw), "Search: press") {
			t.Errorf("keys %v: placeholder still has the Search: prefix", keys)
		}
	}
	// The label stays while typing.
	m, _ := press(withStores(), "/", "x")
	if !strings.Contains(logging.StripANSI(m.View().Content), "Search: x█") {
		t.Error("Search: label missing while typing")
	}
}

func TestPageHint(t *testing.T) {
	const hint = "Use tab to toggle between secret stores and databases"
	for _, keys := range [][]string{{}, {"tab"}} {
		m, _ := press(withStores(), keys...)
		lines := strings.Split(logging.StripANSI(m.View().Content), "\n")
		// Right under the search box, on both pages.
		i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Press / to search ") })
		if i < 0 || i+1 >= len(lines) || strings.TrimRight(lines[i+1], " ") != hint || strings.TrimSpace(lines[i+2]) != "" {
			t.Errorf("keys %v: lines after the search box:\n%s", keys, strings.Join(lines[i:i+3], "\n"))
		}
		// Still exactly the screen's height.
		if len(lines) != 30 {
			t.Errorf("keys %v: %d lines", keys, len(lines))
		}
	}
	// Blank while typing in the search box, which keeps its line.
	m, _ := press(withStores(), "/")
	m = typeText(m, "post")
	lines := strings.Split(logging.StripANSI(m.View().Content), "\n")
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "Search: post") })
	if i < 0 || strings.TrimSpace(lines[i+1]) != "" || len(lines) != 30 {
		t.Errorf("while typing:\n%s", strings.Join(lines, "\n"))
	}
	// Back once the filter is applied.
	m, _ = press(m, "enter")
	if !strings.Contains(logging.StripANSI(m.View().Content), hint) {
		t.Error("hint missing after enter")
	}
}

func TestDatabaseShortcutsListStores(t *testing.T) {
	text := logging.StripANSI(withStores().View().Content)
	if !strings.Contains(text, "enter select • tab stores • q quit") {
		t.Errorf("shortcuts:\n%s", text)
	}
}
