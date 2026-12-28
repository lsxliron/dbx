package picker

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lsxliron/dbx/internal/logging"
)

var items = []Item{
	{Alias: "analytics", Family: "clickhouse", Hosts: []string{"ch.internal:9000"}, Stores: []string{"myPass"}, Tags: []string{"prod"}},
	{Alias: "localdev", Family: "postgres", Hosts: []string{"localhost:5432"}},
	{Alias: "mydb1", Family: "postgres", Database: "myPgDatabase",
		Hosts: []string{"localhost:5432", "replica.internal:5433"}, Stores: []string{"myVault"}, Tags: []string{"dev", "test"}},
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	case "ctrl+w":
		return tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
	case "alt+backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace, Mod: tea.ModAlt}
	case "tab":
		return tea.KeyPressMsg{Code: tea.KeyTab}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "home":
		return tea.KeyPressMsg{Code: tea.KeyHome}
	case "end":
		return tea.KeyPressMsg{Code: tea.KeyEnd}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// TestKeyNames checks the names the picker matches are the ones bubbletea
// gives the real keys.
func TestKeyNames(t *testing.T) {
	for name, msg := range map[string]tea.KeyPressMsg{
		"tab":       {Code: tea.KeyTab},
		"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift},
		"pgdown":    {Code: tea.KeyPgDown},
		"pgup":      {Code: tea.KeyPgUp},
		"home":      {Code: tea.KeyHome},
		"end":       {Code: tea.KeyEnd},
		"space":     {Code: tea.KeySpace, Text: " "},
		"ctrl+d":    {Code: 'd', Mod: tea.ModCtrl},
	} {
		if got := msg.String(); got != name {
			t.Errorf("%s key is named %q", name, got)
		}
	}
	// Tab types nothing into the search box.
	if got := keyText(tea.KeyPressMsg{Code: tea.KeyTab}); got != "" {
		t.Errorf("tab types %q", got)
	}
}

// press sends each key; a key of more than one character that isn't a
// named key is typed letter by letter.
func press(m model, keys ...string) (model, bool) {
	for _, k := range keys {
		next, cmd := m.Update(key(k))
		m = next.(model)
		if cmd != nil {
			if _, ok := cmd().(tea.QuitMsg); ok {
				return m, true
			}
		}
	}
	return m, false
}

func typeText(m model, s string) model {
	for _, r := range s {
		m, _ = press(m, string(r))
	}
	return m
}

func visible(m model) []string {
	var out []string
	for _, i := range m.matches {
		out = append(out, m.items[i].Alias)
	}
	return out
}

func TestNavigateAndSelect(t *testing.T) {
	tests := []struct {
		keys []string
		want string
	}{
		{[]string{"enter"}, "analytics"},
		{[]string{"j", "enter"}, "localdev"},
		{[]string{"j", "j", "j", "j", "enter"}, "mydb1"}, // stops at the last row
		{[]string{"j", "j", "k", "enter"}, "localdev"},
		{[]string{"k", "enter"}, "analytics"}, // stops at the first row
		{[]string{"down", "down", "up", "enter"}, "localdev"},
	}
	for _, tt := range tests {
		m, quit := press(newModel(items), tt.keys...)
		if !quit || m.chosen != tt.want || m.cancelled {
			t.Errorf("%v: chosen %q quit %v", tt.keys, m.chosen, quit)
		}
	}
}

func TestQuit(t *testing.T) {
	for _, k := range []string{"q", "ctrl+c"} {
		m, quit := press(newModel(items), k)
		if !quit || !m.cancelled {
			t.Errorf("%s: quit %v cancelled %v", k, quit, m.cancelled)
		}
	}
	// Esc outside the search box does nothing.
	if _, quit := press(newModel(items), "esc"); quit {
		t.Error("esc quit")
	}
}

func TestSearch(t *testing.T) {
	m, _ := press(newModel(items), "/")
	if !m.searching {
		t.Fatal("/ didn't open the search box")
	}
	tests := []struct {
		query string
		want  []string
	}{
		{"local", []string{"localdev", "mydb1"}},    // name (and localhost)
		{"localdev", []string{"localdev"}},          // name
		{"analy", []string{"analytics"}},            // name prefix
		{"click", []string{"analytics"}},            // family
		{"POSTGRES", []string{"localdev", "mydb1"}}, // case-insensitive
		{"replica", []string{"mydb1"}},              // any host, not only the first
		{"myvault", []string{"mydb1"}},              // secret store name
		{"mypass", []string{"analytics"}},           // secret store name
		{"mypgdata", []string{"mydb1"}},             // database
		{"postgres 5433", []string{"mydb1"}},        // every word must match
		{"prod", []string{"analytics"}},             // a tag
		{"TEST", []string{"mydb1"}},                 // a tag, any case
		{"test postgres", []string{"mydb1"}},        // a tag and another field
		{"zzz", nil},
	}
	for _, tt := range tests {
		s, _ := press(m, "ctrl+u")
		s = typeText(s, tt.query)
		if got := visible(s); strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("%q: visible %v, want %v", tt.query, got, tt.want)
		}
	}

	// j, k and q are typed into the box while it has focus.
	s := typeText(m, "jkq")
	if s.query != "jkq" || s.cancelled {
		t.Errorf("query %q cancelled %v", s.query, s.cancelled)
	}
	s, _ = press(s, "backspace")
	if s.query != "jk" {
		t.Errorf("after backspace %q", s.query)
	}

	// Enter keeps the filter and returns to the table; a second Enter picks
	// the highlighted match.
	s, _ = press(m, "ctrl+u")
	s = typeText(s, "postgres")
	s, quit := press(s, "enter")
	if quit || s.searching || s.query != "postgres" || strings.Join(visible(s), ",") != "localdev,mydb1" {
		t.Fatalf("enter in search: quit %v searching %v query %q visible %v", quit, s.searching, s.query, visible(s))
	}
	text := logging.StripANSI(s.View().Content)
	if strings.Contains(text, "analytics") || !strings.Contains(text, "Search: postgres") || !strings.Contains(text, "esc clear filter") {
		t.Errorf("filtered view:\n%s", text)
	}
	s, quit = press(s, "j", "enter")
	if !quit || s.chosen != "mydb1" {
		t.Errorf("enter after filtering: chosen %q", s.chosen)
	}

	// The arrow keys move within the matches while typing.
	s = typeText(m, "postgres")
	s, _ = press(s, "down", "enter", "enter")
	if s.chosen != "mydb1" {
		t.Errorf("arrows in search: chosen %q", s.chosen)
	}

	// Esc outside the box clears an applied filter; / edits it again.
	s = typeText(m, "click")
	s, _ = press(s, "enter", "/")
	if !s.searching || s.query != "click" {
		t.Errorf("/ after enter: searching %v query %q", s.searching, s.query)
	}
	s, _ = press(s, "enter", "esc")
	if s.query != "" || len(s.matches) != 3 {
		t.Errorf("esc after enter: query %q matches %d", s.query, len(s.matches))
	}

	// Esc clears the search and gives j/k/q back.
	s = typeText(m, "click")
	s, _ = press(s, "esc")
	if s.searching || s.query != "" || len(s.matches) != 3 {
		t.Errorf("esc: searching %v query %q matches %d", s.searching, s.query, len(s.matches))
	}
	if _, quit := press(s, "q"); !quit {
		t.Error("q doesn't quit after esc")
	}

	// Enter with no matches does nothing.
	s = typeText(m, "zzz")
	if _, quit := press(s, "enter"); quit {
		t.Error("enter quit with no matches")
	}

	// Ctrl-W and Alt-Backspace delete the last word.
	for _, k := range []string{"ctrl+w", "alt+backspace"} {
		s = typeText(m, "post local  ")
		s, _ = press(s, k)
		if s.query != "post " || strings.Join(visible(s), ",") != "localdev,mydb1" {
			t.Errorf("%s: query %q visible %v", k, s.query, visible(s))
		}
		s, _ = press(s, k)
		if s.query != "" || len(s.matches) != 3 {
			t.Errorf("%s twice: query %q", k, s.query)
		}
	}

	// Pasting goes into the box.
	next, _ := m.Update(tea.PasteMsg{Content: "ch.internal"})
	if got := visible(next.(model)); len(got) != 1 || got[0] != "analytics" {
		t.Errorf("paste: %v", got)
	}
}

func TestView(t *testing.T) {
	m := newModel(items)
	v := m.View()
	if !v.AltScreen {
		t.Error("not in the alternate screen")
	}
	text := logging.StripANSI(v.Content)
	for _, want := range []string{
		bannerLast(),                         // banner
		"Press / to search",                  // search box
		"NAME", "FAMILY", "DATABASE", "TAGS", // columns
		"> analytics", "clickhouse", "-", "prod", // selected row
		"mydb1", "myPgDatabase", "dev, test", // other rows
		"j down", "k up", "/ filter", "enter select", "q quit", // shortcuts
	} {
		if !strings.Contains(text, want) {
			t.Errorf("view lacks %q:\n%s", want, text)
		}
	}
	for _, hidden := range []string{"localhost:5432", "myVault"} {
		if strings.Contains(text, hidden) {
			t.Errorf("view shows %q:\n%s", hidden, text)
		}
	}

	s, _ := press(m, "/")
	s = typeText(s, "zzz")
	text = logging.StripANSI(s.View().Content)
	if !strings.Contains(text, "Search: zzz█") || !strings.Contains(text, "no matches") || !strings.Contains(text, "esc clear filter") || !strings.Contains(text, "enter done") {
		t.Errorf("search view:\n%s", text)
	}
}

func TestScrolling(t *testing.T) {
	var many []Item
	for i := 0; i < 30; i++ {
		many = append(many, Item{Alias: string(rune('a'+i%26)) + string(rune('a'+i/26)), Family: "postgres"})
	}
	// 25 lines: banner and blank line, search box, hint and blank line (3),
	// box chrome 4, shortcuts 1.
	// 12 lines: too short for the banner, so 12-3-4-1 = 4 rows.
	for _, tt := range []struct{ height, rows int }{{25, 25 - bannerLines - searchLines - boxChrome - shortcutLines}, {12, 4}} {
		next, _ := newModel(many).Update(tea.WindowSizeMsg{Width: 80, Height: tt.height})
		m := next.(model)
		for i := 0; i < 15; i++ {
			m, _ = press(m, "j")
		}
		text := logging.StripANSI(m.View().Content)
		if rows := strings.Count(text, "postgres"); rows != tt.rows {
			t.Errorf("height %d: %d rows shown, want %d:\n%s", tt.height, rows, tt.rows, text)
		}
		if !strings.Contains(text, "> "+many[15].Alias) || !strings.Contains(text, " 16/30 ") {
			t.Errorf("height %d: selected row or position not shown:\n%s", tt.height, text)
		}
		if got := strings.Contains(text, bannerLast()); got != (tt.height >= minBannerHeight) {
			t.Errorf("height %d: banner shown = %v", tt.height, got)
		}
	}
}

// TestFillsHeight checks the screen is exactly the terminal's height, with
// the table in a box that grows to fill it and the shortcuts on the last
// line.
func TestFillsHeight(t *testing.T) {
	for _, h := range []int{12, 20, 30, 50} {
		for _, w := range []int{50, 80, 140} {
			m := sized(newModel(items), w, h)
			lines := strings.Split(logging.StripANSI(m.View().Content), "\n")
			if len(lines) != h {
				t.Errorf("%dx%d: %d lines, want %d", w, h, len(lines), h)
				continue
			}
			if !strings.HasPrefix(lines[h-1], "j down") {
				t.Errorf("%dx%d: last line is %q, want the shortcuts", w, h, lines[h-1])
			}
			// The box: top border, header, rule, rows, bottom border just
			// above the shortcuts; every box line spans the full width.
			bottom := h - 2
			if !strings.HasPrefix(lines[bottom], "╰") || !strings.HasSuffix(lines[bottom], "╯") {
				t.Errorf("%dx%d: line %d isn't the box's bottom: %q", w, h, bottom, lines[bottom])
			}
			top := -1
			for i, l := range lines {
				if strings.HasPrefix(l, "╭") {
					top = i
					break
				}
			}
			if top < 0 || !strings.HasPrefix(lines[top+2], "├") {
				t.Fatalf("%dx%d: no box header:\n%s", w, h, strings.Join(lines, "\n"))
			}
			for i := top; i <= bottom; i++ {
				if ansi.StringWidth(lines[i]) != w {
					t.Errorf("%dx%d: box line %d is %d wide: %q", w, h, i, ansi.StringWidth(lines[i]), lines[i])
				}
				if i > top && i < bottom && i != top+2 && (!strings.HasPrefix(lines[i], "│") || !strings.HasSuffix(lines[i], "│")) {
					t.Errorf("%dx%d: box line %d lacks its borders: %q", w, h, i, lines[i])
				}
			}
			if !strings.Contains(lines[bottom], " 1/3 ") {
				t.Errorf("%dx%d: bottom border lacks the position: %q", w, h, lines[bottom])
			}
		}
	}
}

func sized(m model, w, h int) model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	return next.(model)
}

// tableLines returns the raw header, rule and row lines of the view.
func tableLines(m model) []string {
	lines := strings.Split(m.View().Content, "\n")
	var out []string
	inTable := false
	for _, l := range lines {
		plain := logging.StripANSI(l)
		if strings.HasPrefix(plain, "╭") {
			inTable = true
		}
		if inTable {
			out = append(out, l)
		}
		if strings.HasPrefix(plain, "╰") {
			break
		}
	}
	return out
}

func TestFullWidthAndResize(t *testing.T) {
	m := newModel(items)
	for _, w := range []int{120, 70, 50, 30} {
		m = sized(m, w, 40)
		for _, l := range tableLines(m) {
			if got := ansi.StringWidth(l); got != w {
				t.Errorf("width %d: line is %d wide: %q", w, got, logging.StripANSI(l))
			}
		}
		for _, l := range strings.Split(m.View().Content, "\n") {
			if ansi.StringWidth(l) > w {
				t.Errorf("width %d: line overflows: %q", w, logging.StripANSI(l))
			}
		}
	}
	// Narrow: long cells are cut with an ellipsis.
	if text := logging.StripANSI(m.View().Content); !strings.Contains(text, "…") {
		t.Errorf("no truncation at width 30:\n%s", text)
	}
	// Wide: the columns spread across the screen rather than packing left.
	m = sized(m, 120, 40)
	header := logging.StripANSI(tableLines(m)[1])
	if i := strings.Index(header, "TAGS"); i < 80 {
		t.Errorf("TAGS starts at column %d at width 120:\n%s", i, header)
	}
	for _, col := range []string{"FAMILY", "DATABASE"} {
		if i := strings.Index(header, col); i < 25 {
			t.Errorf("%s starts at column %d at width 120:\n%s", col, i, header)
		}
	}

	// Wide again: nothing is cut.
	m = sized(m, 120, 40)
	if text := logging.StripANSI(m.View().Content); strings.Contains(text, "…") || !strings.Contains(text, "myPgDatabase") {
		t.Errorf("cut at width 120:\n%s", text)
	}
}

func TestHighlightCoversTags(t *testing.T) {
	m, _ := press(sized(newModel(items), 100, 40), "j", "j") // mydb1, which has tags
	var row string
	for _, l := range tableLines(m) {
		if strings.HasPrefix(logging.StripANSI(l), "│ > ") {
			row = l
		}
	}
	plain := logging.StripANSI(row)
	if !strings.Contains(plain, "mydb1") || !strings.Contains(plain, "dev, test") {
		t.Fatalf("selected row = %q", plain)
	}
	// Between the borders, the row is one styled run that spans the whole
	// inside of the box: it starts with the highlight style and no text
	// follows its final reset.
	bar := borderStyle.Render("│")
	inside, ok := strings.CutPrefix(row, bar)
	inside, ok2 := strings.CutSuffix(inside, bar)
	if !ok || !ok2 {
		t.Fatalf("selected row lacks its borders: %q", row)
	}
	last := strings.LastIndex(inside, "\x1b[")
	if !strings.HasPrefix(inside, "\x1b[") || logging.StripANSI(inside[last:]) != "" {
		t.Errorf("highlight doesn't cover the whole row: %q", inside)
	}
	if ansi.StringWidth(inside) != 98 {
		t.Errorf("highlight is %d wide, want 98 (the box's inside)", ansi.StringWidth(inside))
	}
}

func TestUppercaseTyping(t *testing.T) {
	m, _ := press(newModel(items), "/")
	// Text reported, as most terminals do.
	s := typeText(m, "MyVAULT")
	if s.query != "MyVAULT" || strings.Join(visible(s), ",") != "mydb1" {
		t.Errorf("query %q visible %v", s.query, visible(s))
	}
	// Shift reported without text.
	s = m
	for _, k := range []tea.KeyPressMsg{
		{Code: 'c', ShiftedCode: 'C', Mod: tea.ModShift},
		{Code: 'l', Mod: tea.ModShift},
		{Code: 'i'},
	} {
		next, _ := s.Update(k)
		s = next.(model)
	}
	if s.query != "CLi" || strings.Join(visible(s), ",") != "analytics" {
		t.Errorf("shifted keys: query %q visible %v", s.query, visible(s))
	}
	// Ctrl and Alt combinations aren't typed.
	next, _ := s.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	if next.(model).query != "CLi" {
		t.Errorf("ctrl+x typed: %q", next.(model).query)
	}
}

func TestColumnWidths(t *testing.T) {
	tests := []struct {
		natural []int
		total   int
		want    []int
	}{
		{[]int{5, 8, 6, 4}, 0, []int{5, 8, 6, 4}},          // unknown width
		{[]int{5, 8, 6, 4}, 40, []int{6, 9, 7, 7}},         // spare width shared equally; the last gets the remainder
		{[]int{20, 10, 30, 30}, 51, []int{10, 10, 10, 10}}, // shared equally
		{[]int{4, 10, 30, 30}, 51, []int{4, 10, 13, 13}},   // narrow ones keep their width
		{[]int{4, 4, 4, 4}, 5, []int{1, 1, 1, 1}},          // never below 1
	}
	for _, tt := range tests {
		if got := columnWidths(tt.natural, tt.total); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("columnWidths(%v, %d) = %v, want %v", tt.natural, tt.total, got, tt.want)
		}
	}
}

func TestVersionInHeader(t *testing.T) {
	m := sized(newModel(items), 100, 30)
	m.version = "dev 942bcd2"
	lines := strings.Split(logging.StripANSI(m.View().Content), "\n")
	// Beside the banner's last line.
	last := bannerLines - 2
	if !strings.HasPrefix(lines[last], strings.Repeat(" ", bannerLeft)+bannerLast()) || !strings.HasSuffix(lines[last], "  dev 942bcd2") {
		t.Errorf("banner's last line = %q", lines[last])
	}
	if strings.Count(strings.Join(lines, "\n"), "942bcd2") != 1 {
		t.Error("version shown more than once")
	}

	// Too short for the banner: in the box's top border instead.
	m = sized(m, 100, 12)
	lines = strings.Split(logging.StripANSI(m.View().Content), "\n")
	top := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "╭") {
			top = l
		}
	}
	if !strings.Contains(top, " dbx dev 942bcd2 ") || ansi.StringWidth(top) != 100 {
		t.Errorf("top border = %q", top)
	}
	if len(lines) != 12 {
		t.Errorf("%d lines, want 12", len(lines))
	}

	// Narrow: the banner line is cut rather than wrapped.
	m = sized(m, 22, 30)
	for _, l := range strings.Split(m.View().Content, "\n") {
		if ansi.StringWidth(l) > 22 {
			t.Errorf("line overflows: %q", logging.StripANSI(l))
		}
	}

	// No version: the banner alone.
	m = sized(newModel(items), 100, 30)
	if l := strings.Split(logging.StripANSI(m.View().Content), "\n")[last]; strings.TrimRight(l, " ") != strings.Repeat(" ", bannerLeft)+bannerLast() {
		t.Errorf("banner's last line without a version = %q", l)
	}
}

// bannerLast is the banner's last line.
func bannerLast() string {
	lines := strings.Split(Banner, "\n")
	return lines[len(lines)-1]
}

// TestBannerLayout checks the layout follows the banner's height, and that
// each banner line gets a colour of the gradient.
func TestBannerLayout(t *testing.T) {
	n := strings.Count(Banner, "\n") + 1
	if bannerLines != bannerTop+n+1 {
		t.Errorf("bannerLines = %d, want %d (the top margin, the banner and a blank line)", bannerLines, bannerTop+n+1)
	}
	if len(bannerGradient) < n {
		t.Errorf("%d gradient colours for a %d-line banner", len(bannerGradient), n)
	}
	for _, h := range []int{minBannerHeight, 40} {
		m := sized(newModel(items), 100, h)
		lines := strings.Split(logging.StripANSI(m.View().Content), "\n")
		if len(lines) != h {
			t.Errorf("height %d: %d lines", h, len(lines))
			continue
		}
		// The top margin is blank; the banner starts after it, indented.
		for i := 0; i < bannerTop; i++ {
			if strings.TrimSpace(lines[i]) != "" {
				t.Errorf("height %d: margin line %d = %q", h, i, lines[i])
			}
		}
		for i, b := range strings.Split(Banner, "\n") {
			if !strings.HasPrefix(lines[bannerTop+i], strings.Repeat(" ", bannerLeft)+b) {
				t.Errorf("height %d: banner line %d = %q", h, i, lines[bannerTop+i])
			}
		}
	}
}

// TestOnlySelectedRowHasBackground checks the picker leaves the terminal's
// background alone: only the selected row sets a background colour, on the
// main screen and in the config popup.
func TestOnlySelectedRowHasBackground(t *testing.T) {
	its := append([]Item(nil), items...)
	its[1].Config = "[db.localdev]\nfamily = \"postgres\" # comment\nhosts = [\"localhost:5432\"]\nparams = { a = 1 }\n"
	m := sized(newModel(its), 100, 30)
	m.version = "dev 942bcd2"
	m, _ = press(m, "j")
	bg := regexp.MustCompile(`\x1b\[[0-9;:]*(;|\[)48[;:]`)
	for _, screen := range []model{m, func() model { p, _ := press(m, "y"); return p }()} {
		for _, l := range strings.Split(screen.View().Content, "\n") {
			plain := logging.StripANSI(l)
			hasBG := bg.MatchString(l) || strings.Contains(l, "\x1b[48")
			if hasBG && !strings.Contains(plain, "> localdev") {
				t.Errorf("line sets a background: %q", plain)
			}
		}
	}
	// The selected row does have one.
	if !strings.Contains(m.View().Content, "48;2;") && !strings.Contains(m.View().Content, "48:2:") {
		t.Error("the selected row has no background colour")
	}
}
