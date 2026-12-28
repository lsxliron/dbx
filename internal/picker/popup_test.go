package picker

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/lsxliron/dbx/internal/logging"
)

const mydb1Config = `[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "replica.internal:5433"]
database = "myPgDatabase"
tags = ["dev", "test"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { connect_timeout = 5, sslmode = "disable" }
`

func withConfig() []Item {
	its := append([]Item(nil), items...)
	its[2].Config = mydb1Config
	return its
}

func TestPopupOpensAndCloses(t *testing.T) {
	for _, closer := range []string{"esc", "q", "y"} {
		m, _ := press(sized(newModel(withConfig()), 100, 40), "j", "j", "y")
		if !m.viewing || m.viewItem != 2 {
			t.Fatalf("y didn't open the popup on mydb1: viewing %v item %d", m.viewing, m.viewItem)
		}
		m, quit := press(m, closer)
		if quit || m.viewing || m.cancelled {
			t.Errorf("%s: quit %v viewing %v cancelled %v", closer, quit, m.viewing, m.cancelled)
		}
		if m.cursor != 2 {
			t.Errorf("%s: selection moved to %d", closer, m.cursor)
		}
	}
	// Ctrl-C still quits from the popup.
	m, _ := press(newModel(withConfig()), "y")
	if _, quit := press(m, "ctrl+c"); !quit {
		t.Error("ctrl+c didn't quit from the popup")
	}
}

func TestPopupIsReadOnly(t *testing.T) {
	m, _ := press(sized(newModel(withConfig()), 100, 40), "j", "j", "y")
	for _, k := range []string{"enter", "/", "x", "backspace", "ctrl+w"} {
		next, quit := press(m, k)
		if quit || !next.viewing || next.searching || next.query != "" || next.chosen != "" {
			t.Errorf("%s changed state: quit %v viewing %v searching %v query %q chosen %q",
				k, quit, next.viewing, next.searching, next.query, next.chosen)
		}
	}
}

func TestPopupContent(t *testing.T) {
	m, _ := press(sized(newModel(withConfig()), 160, 40), "j", "j", "y") // popup 80 wide: nothing wraps
	text := logging.StripANSI(m.View().Content)
	for _, want := range append(strings.Split(strings.TrimSpace(mydb1Config), "\n"), "mydb1 (read-only)", "esc close", "NAME") {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
	for _, l := range strings.Split(m.View().Content, "\n") {
		if ansi.StringWidth(l) > 160 {
			t.Errorf("line overflows: %q", logging.StripANSI(l))
		}
	}

	// An entry without config text says so.
	m, _ = press(newModel(withConfig()), "y")
	if text := logging.StripANSI(m.View().Content); !strings.Contains(text, "isn't available") {
		t.Errorf("missing config:\n%s", text)
	}

	// No matches: y does nothing. While searching, y is typed.
	m, _ = press(newModel(withConfig()), "/")
	m = typeText(m, "zzz")
	m, _ = press(m, "enter", "y")
	if m.viewing {
		t.Error("popup opened with no matches")
	}
	m, _ = press(newModel(withConfig()), "/", "y")
	if m.viewing || m.query != "y" {
		t.Errorf("y while searching: viewing %v query %q", m.viewing, m.query)
	}
}

func longConfig(n int) []Item {
	its := withConfig()
	var long strings.Builder
	long.WriteString("[db.mydb1]\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&long, "key%02d = %d\n", i, i)
	}
	its[2].Config = long.String()
	return its
}

func TestPopupSize(t *testing.T) {
	tests := []struct{ w, h, wantW, wantH int }{
		{120, 40, 60, 30}, // 50% wide, 75% high
		{200, 60, 100, 45},
		{60, 12, 40, 10}, // the minimums
		{30, 8, 30, 8},   // never larger than the screen
	}
	for _, tt := range tests {
		for _, its := range [][]Item{withConfig(), longConfig(100)} {
			m, _ := press(sized(newModel(its), tt.w, tt.h), "j", "j", "y")
			box := m.popup()
			if w, h := lipgloss.Width(box), lipgloss.Height(box); w != tt.wantW || h != tt.wantH {
				t.Errorf("screen %dx%d: popup %dx%d, want %dx%d", tt.w, tt.h, w, h, tt.wantW, tt.wantH)
			}
			for _, l := range strings.Split(m.View().Content, "\n") {
				if ansi.StringWidth(l) > tt.w {
					t.Errorf("screen %dx%d: line overflows: %q", tt.w, tt.h, logging.StripANSI(l))
				}
			}
		}
	}
}

func TestPopupWrapsLongLines(t *testing.T) {
	its := withConfig()
	its[2].Config = "[db.mydb1]\nhosts = [\"" + strings.Repeat("a", 30) + ":5432\", \"" + strings.Repeat("b", 30) + ":5433\", \"" + strings.Repeat("c", 30) + ":5434\"]\nfamily = \"postgres\"\n"
	m, _ := press(sized(newModel(its), 80, 40), "j", "j", "y") // popup 40 wide: 34 columns of text
	rows := m.popupLines()
	if len(rows) < 5 {
		t.Fatalf("long line not wrapped: %q", rows)
	}
	var joined strings.Builder
	for i, r := range rows {
		plain := logging.StripANSI(r)
		if w := ansi.StringWidth(plain); w > 34 {
			t.Errorf("row %d is %d wide: %q", i, w, plain)
		}
		if i > 1 && i < len(rows)-1 && !strings.HasPrefix(plain, wrapIndent) {
			t.Errorf("continuation row %d isn't indented: %q", i, plain)
		}
		joined.WriteString(strings.TrimPrefix(plain, wrapIndent))
	}
	// No text is lost: every host is there in full.
	all := strings.ReplaceAll(joined.String(), " ", "")
	for _, h := range []string{strings.Repeat("a", 30) + ":5432", strings.Repeat("b", 30) + ":5433", strings.Repeat("c", 30) + ":5434", `family="postgres"`} {
		if !strings.Contains(all, h) {
			t.Errorf("wrapped text lacks %q: %q", h, all)
		}
	}
}

func TestPopupScrolls(t *testing.T) {
	m, _ := press(sized(newModel(longConfig(30)), 80, 20), "j", "j", "y") // popup 40x15: 9 body rows
	text := logging.StripANSI(m.View().Content)
	if !strings.Contains(text, "1–9 of 31") || !strings.Contains(text, "j/k scroll") || !strings.Contains(text, "┃") || strings.Contains(text, "key15") {
		t.Errorf("first page:\n%s", text)
	}
	for i := 0; i < 50; i++ {
		m, _ = press(m, "j")
	}
	text = logging.StripANSI(m.View().Content)
	if !strings.Contains(text, "23–31 of 31") || !strings.Contains(text, "key29") {
		t.Errorf("last page:\n%s", text)
	}
	m, _ = press(m, "k", "up")
	if !strings.Contains(logging.StripANSI(m.View().Content), "21–29 of 31") {
		t.Errorf("after k, up:\n%s", logging.StripANSI(m.View().Content))
	}
	steps := []struct {
		key  string
		want int
	}{
		{"g", 0}, {"pgdown", 9}, {"pgdown", 18}, {"pgdown", 22}, {"pgup", 13}, {"G", 22}, {"home", 0}, {"end", 22},
	}
	for _, st := range steps {
		m, _ = press(m, st.key)
		if m.viewOffset != st.want {
			t.Errorf("after %s: offset %d, want %d", st.key, m.viewOffset, st.want)
		}
	}
	// Reopening starts at the top.
	m, _ = press(m, "esc", "y")
	if m.viewOffset != 0 {
		t.Errorf("reopened at offset %d", m.viewOffset)
	}

	// A short config doesn't scroll: no scrollbar or position, and the box
	// keeps its size.
	m, _ = press(sized(newModel(withConfig()), 160, 40), "j", "j", "y")
	text = logging.StripANSI(m.View().Content)
	if strings.Contains(text, "┃") || strings.Contains(text, " of ") || strings.Contains(text, "j/k scroll") {
		t.Errorf("short config shows scrolling:\n%s", text)
	}
	if before := m.viewOffset; true {
		m, _ = press(m, "j", "G", "pgdown")
		if m.viewOffset != before {
			t.Errorf("short config scrolled to %d", m.viewOffset)
		}
	}
}

func TestScrollbar(t *testing.T) {
	plain := func(bar []string) string { return logging.StripANSI(strings.Join(bar, "")) }
	tests := []struct {
		rows, total, offset int
		want                string
	}{
		{4, 8, 0, "┃┃││"},
		{4, 8, 4, "││┃┃"},
		{4, 8, 2, "│┃┃│"},
		{4, 100, 0, "┃│││"}, // the thumb is at least one row
		{4, 100, 96, "│││┃"},
	}
	for _, tt := range tests {
		if got := plain(scrollbar(tt.rows, tt.total, tt.offset)); got != tt.want {
			t.Errorf("scrollbar(%d, %d, %d) = %q, want %q", tt.rows, tt.total, tt.offset, got, tt.want)
		}
	}
}

func TestShortcutListsY(t *testing.T) {
	text := logging.StripANSI(newModel(items).View().Content)
	if !strings.Contains(text, "y view config") {
		t.Errorf("shortcuts:\n%s", text)
	}
}

func TestHighlightTOML(t *testing.T) {
	sp := " "
	tests := []struct{ in, want string }{
		{"", ""},
		{"[db.mydb1]", tomlHeader.Render("[db.mydb1]")},
		{"[db.x] # note", tomlHeader.Render("[db.x] ") + tomlComment.Render("# note")},
		{"# comment", tomlComment.Render("# comment")},
		{`family = "postgres"`, tomlKey.Render("family") + sp + tomlPunct.Render("=") + sp + tomlString.Render(`"postgres"`)},
		{`password = "myVault://db/x#password"`, tomlKey.Render("password") + sp + tomlPunct.Render("=") + sp + tomlRef.Render(`"myVault://db/x#password"`)},
		{`port = 5432`, tomlKey.Render("port") + sp + tomlPunct.Render("=") + sp + tomlLiteral.Render("5432")},
		{`on = true # yes`, tomlKey.Render("on") + sp + tomlPunct.Render("=") + sp + tomlLiteral.Render("true") + sp + tomlComment.Render("# yes")},
		{`tags = ["a", "b"]`, tomlKey.Render("tags") + sp + tomlPunct.Render("=") + sp + tomlPunct.Render("[") + tomlString.Render(`"a"`) + tomlPunct.Render(",") + sp + tomlString.Render(`"b"`) + tomlPunct.Render("]")},
		{`p = { a = 1, "b c" = "x" }`, tomlKey.Render("p") + sp + tomlPunct.Render("=") + sp + tomlPunct.Render("{") + sp + tomlKey.Render("a") + sp + tomlPunct.Render("=") + sp + tomlLiteral.Render("1") + tomlPunct.Render(",") + sp + tomlKey.Render(`"b c"`) + sp + tomlPunct.Render("=") + sp + tomlString.Render(`"x"`) + sp + tomlPunct.Render("}")},
		{`s = "a \"q\" # not a comment"`, tomlKey.Render("s") + sp + tomlPunct.Render("=") + sp + tomlString.Render(`"a \"q\" # not a comment"`)},
		{`s = "unterminated`, tomlKey.Render("s") + sp + tomlPunct.Render("=") + sp + tomlString.Render(`"unterminated`)},
	}
	for _, tt := range tests {
		if got := highlightTOML(tt.in); got != tt.want {
			t.Errorf("highlightTOML(%q) =\n%q\nwant\n%q", tt.in, got, tt.want)
		}
		if plain := logging.StripANSI(highlightTOML(tt.in)); plain != tt.in {
			t.Errorf("highlighting changed the text: %q -> %q", tt.in, plain)
		}
	}
	// Different token kinds get different colours.
	if tomlKey.Render("x") == tomlString.Render("x") || tomlString.Render("x") == tomlRef.Render("x") {
		t.Error("token styles aren't distinct")
	}
}
