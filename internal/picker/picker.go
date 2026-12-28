// Package picker is the interactive connection picker shown by plain `dbx`.
//
// The screen has, from top to bottom: a "dbx" banner, a search box, a table,
// and the keyboard shortcuts. There are two screens: the databases (name,
// family, database, tags), shown first, and the secret stores (name, kind);
// Tab switches between them, and each keeps its own filter and selection.
// Pressing / focuses the search box; typing filters the table as you type,
// and Enter keeps the filter and returns to the table. Pressing y opens a
// read-only popup with the selected row's config.
package picker

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Item is one connection in the picker.
type Item struct {
	Alias    string
	Family   string
	Database string
	Hosts    []string // searched, not shown
	Stores   []string // secret stores the credentials come from; searched, not shown
	Tags     []string
	Config   string // the entry's [db.<alias>] table as TOML, for the y view
}

// Store is one secret store in the picker's stores screen.
type Store struct {
	Name   string
	Kind   string // "vault", "pass"
	Config string // the store's [secretStore.<name>] table as TOML, for the y view
}

// page is which list the picker shows.
type page int

const (
	dbPage    page = iota // the databases, shown first
	storePage             // the secret stores
)

// listState is a page's filter and selection, kept while the other page is
// shown.
type listState struct {
	ready   bool // filtered at least once
	matches []int
	cursor  int
	offset  int
	query   string
}

// ErrCancelled means the user left the picker without choosing.
var ErrCancelled = errors.New("cancelled")

// Banner is the title, "DBX" in block letters with a shadow.
const Banner = `██████╗ ██████╗ ██╗  ██╗
██╔══██╗██╔══██╗╚██╗██╔╝
██║  ██║██████╔╝ ╚███╔╝
██║  ██║██╔══██╗ ██╔██╗
██████╔╝██████╔╝██╔╝ ██╗
╚═════╝ ╚═════╝ ╚═╝  ╚═╝`

// The banner's margin: blank lines above it and columns before it.
const (
	bannerTop  = 1
	bannerLeft = 2
)

// bannerLines is the lines the banner takes: its top margin, its height and
// the blank line after it, so the layout follows the banner if it changes.
var bannerLines = bannerTop + strings.Count(Banner, "\n") + 2

// Screen layout, top to bottom: the banner and a blank line (only on a
// screen tall enough, so short screens keep room for rows), the search box,
// the page hint and a blank line, the table box, which takes every line
// left, and the shortcuts on the last line.
const (
	searchLines     = 3  // the search box, the page hint and a blank line
	boxChrome       = 4  // the box's top border, header, rule and bottom border
	shortcutLines   = 1  // the shortcut line
	minBannerHeight = 20 // the shortest screen that shows the banner
)

// Table layout: the selection marker before each row and the gap between
// columns.
const (
	markerWidth = 2
	columnGap   = 3
)

type model struct {
	version   string // dbx's version, shown in the header
	items     []Item
	stores    []Store
	page      page      // the list shown; the fields below are its state
	other     listState // the other page's state
	matches   []int     // indexes into the shown list that match the query
	cursor    int       // index into matches
	offset    int       // first visible row, for scrolling
	query     string
	searching bool // the search box has focus
	width     int  // terminal width; 0 until known
	height    int  // terminal height; 0 until known
	chosen    string
	cancelled bool

	viewing    bool // the config popup is open
	viewItem   int  // index into the shown list of the row shown
	viewOffset int  // first body line shown, for scrolling
}

func newModel(items []Item) model {
	m := model{items: items}
	m.filter()
	return m
}

// switchTo shows page pg, saving the shown page's filter and selection and
// restoring pg's.
func (m *model) switchTo(pg page) {
	if pg == m.page {
		return
	}
	shown := listState{ready: true, matches: m.matches, cursor: m.cursor, offset: m.offset, query: m.query}
	next := m.other
	m.page, m.other = pg, shown
	m.matches, m.cursor, m.offset, m.query = next.matches, next.cursor, next.offset, next.query
	if !next.ready {
		m.matches = nil
		m.filter()
	}
	m.move(0)
}

// The shown list, row by row.

func (m model) rowCount() int {
	if m.page == storePage {
		return len(m.stores)
	}
	return len(m.items)
}

func (m model) rowMatches(i int, query string) bool {
	if m.page == storePage {
		return matchesAll(query, []string{m.stores[i].Name, m.stores[i].Kind})
	}
	return m.items[i].matches(query)
}

func (m model) rowCells(i int) []string {
	if m.page == storePage {
		return []string{m.stores[i].Name, m.stores[i].Kind}
	}
	it := m.items[i]
	db := it.Database
	if db == "" {
		db = "-"
	}
	return []string{it.Alias, it.Family, db, strings.Join(it.Tags, ", ")}
}

func (m model) rowTitle(i int) string {
	if m.page == storePage {
		return m.stores[i].Name
	}
	return m.items[i].Alias
}

func (m model) rowConfig(i int) string {
	if m.page == storePage {
		return m.stores[i].Config
	}
	return m.items[i].Config
}

func (m model) headers() []string {
	if m.page == storePage {
		return []string{"NAME", "KIND"}
	}
	return []string{"NAME", "FAMILY", "DATABASE", "TAGS"}
}

func (m model) styles() []lipgloss.Style {
	if m.page == storePage {
		return storeColumnStyles
	}
	return columnStyles
}

// searchText is what the query is matched against: name, family, database,
// tags, hosts and secret store names.
func (it Item) searchText() []string {
	fields := []string{it.Alias, it.Family, it.Database}
	fields = append(fields, it.Tags...)
	fields = append(fields, it.Hosts...)
	return append(fields, it.Stores...)
}

// matches reports whether every word of query is a case-insensitive
// substring of one of the item's searched fields.
func (it Item) matches(query string) bool {
	return matchesAll(query, it.searchText())
}

// matchesAll reports whether every word of query is a case-insensitive
// substring of one of fields.
func matchesAll(query string, fields []string) bool {
	for _, word := range strings.Fields(strings.ToLower(query)) {
		found := false
		for _, f := range fields {
			if strings.Contains(strings.ToLower(f), word) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (m *model) filter() {
	m.matches = m.matches[:0]
	for i := range m.rowCount() {
		if m.rowMatches(i, m.query) {
			m.matches = append(m.matches, i)
		}
	}
	m.cursor, m.offset = 0, 0
}

func (m *model) move(delta int) {
	if len(m.matches) == 0 {
		return
	}
	m.cursor = min(max(m.cursor+delta, 0), len(m.matches)-1)
	if rows := m.visibleRows(); rows > 0 {
		if m.cursor < m.offset {
			m.offset = m.cursor
		} else if m.cursor >= m.offset+rows {
			m.offset = m.cursor - rows + 1
		}
		// After the window grows, show as many rows as fit.
		m.offset = max(min(m.offset, len(m.matches)-rows), 0)
	}
}

// showBanner reports whether the screen is tall enough for the banner.
func (m model) showBanner() bool {
	return m.height == 0 || m.height >= minBannerHeight
}

// visibleRows is how many table rows fit in the box; 0 means no limit (the
// size isn't known yet).
func (m model) visibleRows() int {
	if m.height == 0 {
		return 0
	}
	above := searchLines
	if m.showBanner() {
		above += bannerLines
	}
	return max(m.height-above-boxChrome-shortcutLines, 1)
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.move(0)
	case tea.PasteMsg:
		if m.searching {
			m.query += strings.ReplaceAll(msg.Content, "\n", " ")
			m.filter()
		}
	case tea.KeyPressMsg:
		return m.key(msg)
	}
	return m, nil
}

func (m model) key(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	k := msg.String()
	if m.viewing {
		return m.popupKey(k)
	}
	switch k {
	case "ctrl+c": // always quits, though it isn't listed
		m.cancelled = true
		return m, tea.Quit
	case "enter":
		if m.searching {
			// Keep the filter and go back to the table.
			m.searching = false
			if strings.TrimSpace(m.query) == "" {
				m.query = ""
			}
			return m, nil
		}
		if len(m.matches) == 0 {
			return m, nil
		}
		if m.page == storePage {
			// A store isn't something to connect to: Enter shows its config.
			m.viewing, m.viewItem, m.viewOffset = true, m.matches[m.cursor], 0
			return m, nil
		}
		m.chosen = m.items[m.matches[m.cursor]].Alias
		return m, tea.Quit
	case "up":
		m.move(-1)
		return m, nil
	case "down":
		m.move(1)
		return m, nil
	}

	if m.searching {
		switch k {
		case "esc":
			m.searching, m.query = false, ""
			m.filter()
		case "backspace":
			if m.query != "" {
				_, size := utf8.DecodeLastRuneInString(m.query)
				m.query = m.query[:len(m.query)-size]
				m.filter()
			}
		case "ctrl+u":
			m.query = ""
			m.filter()
		case "ctrl+w", "alt+backspace":
			m.query = deleteWord(m.query)
			m.filter()
		default:
			if t := keyText(msg); t != "" {
				m.query += t
				m.filter()
			}
		}
		return m, nil
	}

	switch k {
	case "j":
		m.move(1)
	case "k":
		m.move(-1)
	case "/":
		m.searching = true
	case "tab", "shift+tab":
		// Two pages, so either direction shows the other.
		if m.page == dbPage {
			m.switchTo(storePage)
		} else {
			m.switchTo(dbPage)
		}
	case "y":
		if len(m.matches) > 0 {
			m.viewing, m.viewItem, m.viewOffset = true, m.matches[m.cursor], 0
		}
	case "esc":
		if m.query != "" {
			m.query = ""
			m.filter()
		}
	case "q":
		m.cancelled = true
		return m, tea.Quit
	}
	return m, nil
}

// popupKey handles keys while the config popup is open. The popup is
// read-only: it scrolls and closes.
func (m model) popupKey(k string) (tea.Model, tea.Cmd) {
	page := m.popupBodyRows()
	switch k {
	case "ctrl+c":
		m.cancelled = true
		return m, tea.Quit
	case "esc", "q", "y":
		m.viewing = false
	case "j", "down":
		m.scrollPopup(1)
	case "k", "up":
		m.scrollPopup(-1)
	case "pgdown", "space", "ctrl+d":
		m.scrollPopup(page)
	case "pgup", "ctrl+u":
		m.scrollPopup(-page)
	case "g", "home":
		m.viewOffset = 0
	case "G", "end":
		m.scrollPopup(len(m.popupLines()))
	}
	return m, nil
}

func (m *model) scrollPopup(delta int) {
	total := len(m.popupLines())
	m.viewOffset = min(max(m.viewOffset+delta, 0), max(total-m.popupBodyRows(), 0))
}

// popupLines returns the config as display rows: highlighted, and with
// lines too long for the popup wrapped, continuation rows indented, so no
// text is hidden.
func (m model) popupLines() []string {
	text := strings.TrimRight(m.rowConfig(m.viewItem), "\n")
	if text == "" {
		return []string{dimStyle.Render("(the config isn't available)")}
	}
	width := m.popupTextWidth()
	var rows []string
	for _, l := range strings.Split(text, "\n") {
		hl := highlightTOML(l)
		if width <= 0 || ansi.StringWidth(hl) <= width {
			rows = append(rows, hl)
			continue
		}
		parts := strings.Split(ansi.Wrap(hl, width-len(wrapIndent), " ,"), "\n")
		rows = append(rows, parts[0])
		for _, p := range parts[1:] {
			rows = append(rows, wrapIndent+p)
		}
	}
	return rows
}

// wrapIndent starts each continuation row of a wrapped config line.
const wrapIndent = "    "

// popupTextWidth is the width of the config text: the popup's inside minus
// the scrollbar column and its gap. 0 means the screen size isn't known, so
// lines aren't wrapped.
func (m model) popupTextWidth() int {
	w, _ := m.popupSize()
	if w == 0 {
		return 0
	}
	return max(w-4-2, len(wrapIndent)+1)
}

// Popup size, as a share of the screen. Very small screens get at least
// the minimums, but never more than the screen.
const (
	popupWidthPct  = 50
	popupHeightPct = 75
	popupMinWidth  = 40
	popupMinHeight = 10
)

// popupSize returns the popup's outer size, border included, or 0, 0 when
// the screen size isn't known yet.
func (m model) popupSize() (w, h int) {
	if m.width <= 0 || m.height <= 0 {
		return 0, 0
	}
	w = min(max(m.width*popupWidthPct/100, popupMinWidth), m.width)
	h = min(max(m.height*popupHeightPct/100, popupMinHeight), m.height)
	return w, h
}

// popupBodyRows is how many config lines fit: the popup's height minus the
// border (2), the title and the blank line after it, and the blank line and
// footer at the bottom (4).
func (m model) popupBodyRows() int {
	_, h := m.popupSize()
	if h == 0 {
		return max(len(m.popupLines()), 1)
	}
	return max(h-2-4, 1)
}

// scrollbar returns one character per body row: a track with a thumb whose
// size and position show the visible part of total lines.
func scrollbar(rows, total, offset int) []string {
	thumb := max(rows*rows/total, 1)
	pos := 0
	if total > rows {
		pos = offset * (rows - thumb) / (total - rows)
	}
	bar := make([]string, rows)
	for i := range bar {
		if i >= pos && i < pos+thumb {
			bar[i] = thumbStyle.Render("┃")
		} else {
			bar[i] = dimStyle.Render("│")
		}
	}
	return bar
}

// popup renders the read-only config box: 50% of the screen wide and 75%
// high, with the config scrolling inside it.
func (m model) popup() string {
	lines := m.popupLines()
	rows := m.popupBodyRows()
	start := min(m.viewOffset, max(len(lines)-rows, 0))
	end := min(start+rows, len(lines))
	scrollable := len(lines) > rows

	w, _ := m.popupSize()
	inner := w - 4 // border and padding
	if w == 0 {
		for _, l := range lines {
			inner = max(inner, ansi.StringWidth(l))
		}
		inner = max(inner, 30)
	}

	// The body: the visible rows, padded to the full height, with a
	// scrollbar on the right when the config doesn't fit. The scrollbar's
	// column is kept free either way, so wrapping doesn't depend on it.
	textWidth := m.popupTextWidth()
	if textWidth == 0 {
		textWidth = inner
	}
	var bar []string
	if scrollable {
		bar = scrollbar(rows, len(lines), start)
	}
	body := make([]string, rows)
	for i := range body {
		text := ""
		if start+i < end {
			text = lines[start+i]
		}
		body[i] = cell(text, textWidth)
		if scrollable {
			body[i] += " " + bar[i]
		} else if w > 0 {
			body[i] += "  "
		}
	}

	keys := []string{keyStyle.Render("esc") + " " + dimStyle.Render("close")}
	if scrollable {
		keys = []string{
			keyStyle.Render("j/k") + " " + dimStyle.Render("scroll"),
			keyStyle.Render("g/G") + " " + dimStyle.Render("top/end"),
			keys[0],
		}
	}
	footer := strings.Join(keys, dimStyle.Render(" • "))
	// The title, with the visible line range on the right when scrolling.
	title := popupTitleStyle.Render(m.rowTitle(m.viewItem)) + dimStyle.Render(" (read-only)")
	if scrollable {
		pos := fmt.Sprintf("%d–%d of %d", start+1, end, len(lines))
		gap := inner - ansi.StringWidth(title) - ansi.StringWidth(pos)
		title += strings.Repeat(" ", max(gap, 1)) + positionStyle.Render(pos)
	}

	all := append([]string{cell(title, inner), cell("", inner)}, body...)
	all = append(all, cell("", inner), cell(footer, inner))
	return popupStyle.Render(strings.Join(all, "\n"))
}

func (m model) View() tea.View {
	v := tea.NewView(m.screen())
	v.AltScreen = true
	return v
}

// keyText returns the text a key types. Some terminals report Shift plus a
// letter without its text, so a shifted printable key uses its shifted form.
func keyText(msg tea.KeyPressMsg) string {
	if msg.Text != "" {
		return msg.Text
	}
	if msg.Mod&^tea.ModShift != 0 || !unicode.IsPrint(msg.Code) {
		return ""
	}
	if msg.Mod&tea.ModShift == 0 {
		return string(msg.Code)
	}
	if msg.ShiftedCode != 0 {
		return string(msg.ShiftedCode)
	}
	return string(unicode.ToUpper(msg.Code))
}

// screen is the full screen: the main view, with the config popup drawn
// over its centre when it is open.
func (m model) screen() string {
	base := m.render()
	if !m.viewing {
		return base
	}
	box := m.popup()
	if m.width <= 0 || m.height <= 0 {
		return base + "\n" + box
	}
	x := max((m.width-lipgloss.Width(box))/2, 0)
	y := max((m.height-lipgloss.Height(box))/2, 0)
	// The compositor draws each layer at its own position, lowest Z first.
	comp := lipgloss.NewCompositor(
		lipgloss.NewLayer(base),
		lipgloss.NewLayer(box).X(x).Y(y).Z(1),
	)
	c := lipgloss.NewCanvas(m.width, m.height)
	c.Compose(comp)
	return c.Render()
}

// render draws the main screen. With the size known, it is exactly the
// screen's height, so the shortcuts sit on the last line.
func (m model) render() string {
	var lines []string
	if m.showBanner() {
		lines = append(lines, m.fit(m.header()), "")
	}
	lines = append(lines, m.fit(m.searchBox()), m.fit(m.pageHint()), "", m.table(), m.fit(m.shortcuts()))
	return strings.Join(lines, "\n")
}

// header is the banner, each line in the next colour of the gradient, with
// the version beside its last line, inside its top and left margin.
func (m model) header() string {
	lines := strings.Split(Banner, "\n")
	width := 0
	for _, l := range lines {
		width = max(width, ansi.StringWidth(l))
	}
	for i, l := range lines {
		style := lipgloss.NewStyle().Bold(true).Foreground(bannerGradient[min(i, len(bannerGradient)-1)])
		lines[i] = strings.Repeat(" ", bannerLeft) + style.Render(l+strings.Repeat(" ", width-ansi.StringWidth(l)))
	}
	if m.version != "" {
		lines[len(lines)-1] += "  " + versionStyle.Render(m.version)
	}
	return strings.Repeat("\n", bannerTop) + strings.Join(lines, "\n")
}

// versionLabel is the version for the table box's top border, used when the
// screen is too short for the banner.
func (m model) versionLabel() string {
	if m.version == "" || m.showBanner() {
		return ""
	}
	return " dbx " + m.version + " "
}

// fit truncates a line to the terminal width, so it never wraps. A
// multi-line string is cut line by line.
func (m model) fit(s string) string {
	if m.width <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, m.width, "…")
	}
	return strings.Join(lines, "\n")
}

func (m model) searchBox() string {
	switch {
	case m.searching:
		return searchStyle.Render("Search: ") + m.query + cursorStyle.Render("█")
	case m.query != "":
		return searchStyle.Render("Search: ") + m.query
	case m.page == storePage:
		return keyHint("/", "to search name or kind")
	default:
		return keyHint("/", "to search name, family, database, tags, hosts or secret store")
	}
}

// keyHint is a help line, "Press <key> <rest>", with the key in the
// shortcut key colour.
func keyHint(key, rest string) string {
	return dimStyle.Render("Press ") + keyStyle.Render(key) + dimStyle.Render(" "+rest)
}

// pageHint is the line under the search box saying how to switch pages. It
// is blank while the search box has focus, where Tab does nothing; the line
// stays, so the layout doesn't move.
func (m model) pageHint() string {
	if m.searching {
		return ""
	}
	return dimStyle.Render("Use ") + keyStyle.Render("tab") + dimStyle.Render(" to toggle between secret stores and databases")
}

// deleteWord removes the last word of s, and the spaces after it, like
// Ctrl-W in a shell.
func deleteWord(s string) string {
	s = strings.TrimRightFunc(s, unicode.IsSpace)
	i := strings.LastIndexFunc(s, unicode.IsSpace)
	return s[:i+1]
}

// cell truncates s to width and pads it to exactly width.
func cell(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(width-ansi.StringWidth(s), 0))
}

// columnWidths fits the columns to total, the terminal width. When the
// table is wider than the screen, columns that fit keep their natural width,
// narrow ones first, and wider ones share what is left. When it is narrower,
// the spare width is shared equally, so the columns spread across the whole
// screen. With total unknown (0), the natural widths are used.
func columnWidths(natural []int, total int) []int {
	widths := append([]int(nil), natural...)
	if total <= 0 {
		return widths
	}
	avail := total - markerWidth - columnGap*(len(natural)-1)
	order := make([]int, len(natural))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return natural[order[a]] < natural[order[b]] })
	remaining := avail
	for k, idx := range order {
		share := remaining / (len(order) - k)
		widths[idx] = max(min(natural[idx], share), 1)
		remaining -= widths[idx]
	}
	// Spread any spare width equally over the columns, so the table spans
	// the screen; the last column takes the remainder of the division.
	if remaining > 0 {
		each := remaining / len(widths)
		for i := range widths {
			widths[i] += each
		}
		widths[len(widths)-1] += remaining - each*len(widths)
	}
	return widths
}

// tabs is the page names for the table box's top border, the shown one
// highlighted.
func (m model) tabs() string {
	names := []struct {
		pg   page
		name string
	}{{dbPage, " Databases "}, {storePage, " Secret Stores "}}
	parts := make([]string, len(names))
	for i, n := range names {
		if n.pg == m.page {
			parts[i] = tabActiveStyle.Render(n.name)
		} else {
			parts[i] = tabStyle.Render(n.name)
		}
	}
	return strings.Join(parts, borderStyle.Render("─"))
}

// table draws the shown list in a bordered box: the header, a rule, and the
// rows. The top border names the pages; with the screen size known the box
// spans the full width and is padded with empty rows to fill the height; the
// bottom border shows the selected row's position.
func (m model) table() string {
	headers := m.headers()
	styles := m.styles()
	rows := make([][]string, len(m.matches))
	for i, idx := range m.matches {
		rows[i] = m.rowCells(idx)
	}
	natural := make([]int, len(headers))
	for i, h := range headers {
		natural[i] = len(h)
	}
	for _, r := range rows {
		for i, c := range r {
			natural[i] = max(natural[i], ansi.StringWidth(c))
		}
	}
	// Inside the box: the screen minus the two borders and a space of
	// padding on each side.
	inner := 0
	if m.width > 0 {
		inner = max(m.width-4, markerWidth+columnGap*(len(headers)-1)+len(headers))
	}
	widths := columnWidths(natural, inner)
	line := func(cells []string) string {
		parts := make([]string, len(cells))
		for i, c := range cells {
			parts[i] = cell(c, widths[i])
		}
		return strings.Join(parts, strings.Repeat(" ", columnGap))
	}
	// colored is a row that isn't selected, each column in its colour.
	colored := func(cells []string) string {
		parts := make([]string, len(cells))
		for i, c := range cells {
			parts[i] = styles[i%len(styles)].Render(cell(c, widths[i]))
		}
		return strings.Join(parts, strings.Repeat(" ", columnGap))
	}
	if inner == 0 {
		inner = markerWidth + columnGap*(len(widths)-1)
		for _, w := range widths {
			inner += w
		}
	}

	bar := borderStyle.Render("│")
	// edge is a top or bottom border with a label on the left (already
	// styled) and one on the right, each a dash in from the corner. A label
	// that doesn't fit is left out, the right one first.
	edge := func(left, right, lab, rlab string) string {
		total := inner + 2
		lw, rw := ansi.StringWidth(lab), ansi.StringWidth(rlab)
		if lw+rw+2 > total {
			rlab, rw = "", 0
		}
		if lw+1 > total {
			lab, lw = "", 0
		}
		lead, trail := min(lw, 1), min(rw, 1)
		mid := total - lw - rw - lead - trail
		return borderStyle.Render(left+strings.Repeat("─", lead)) + lab + borderStyle.Render(strings.Repeat("─", mid)) +
			positionStyle.Render(rlab) + borderStyle.Render(strings.Repeat("─", trail)+right)
	}
	plain := func(s string) string { return bar + " " + cell(s, inner) + " " + bar }

	out := []string{
		edge("╭", "╮", m.tabs(), m.versionLabel()),
		bar + " " + headerStyle.Render(cell("  "+line(headers), inner)) + " " + bar,
		borderStyle.Render("├" + strings.Repeat("─", inner+2) + "┤"),
	}
	start, end := 0, len(rows)
	if n := m.visibleRows(); n > 0 && len(rows) > n {
		start, end = m.offset, min(m.offset+n, len(rows))
	}
	switch {
	case m.rowCount() == 0 && m.page == storePage:
		out = append(out, plain(dimStyle.Render("  no secret stores configured")))
	case len(rows) == 0:
		out = append(out, plain(dimStyle.Render("  no matches")))
	}
	for i := start; i < end; i++ {
		if i == m.cursor {
			// The whole row, tags included, is highlighted from border to
			// border.
			out = append(out, bar+selectedStyle.Render(" "+cell("> "+line(rows[i]), inner)+" ")+bar)
		} else {
			out = append(out, plain("  "+colored(rows[i])))
		}
	}
	// Fill the rest of the screen's height with empty rows.
	for shown := len(out) - 3; shown < m.visibleRows(); shown++ {
		out = append(out, plain(""))
	}
	label := ""
	if len(rows) > 0 {
		label = fmt.Sprintf(" %d/%d ", m.cursor+1, len(rows))
	}
	out = append(out, edge("╰", "╯", "", label))
	return strings.Join(out, "\n")
}

func (m model) shortcuts() string {
	type sc struct{ key, desc string }
	var list []sc
	if m.searching {
		list = []sc{{"type", "to filter"}, {"↑/↓", "move"}, {"enter", "done"}, {"esc", "clear filter"}}
	} else {
		list = []sc{{"j", "down"}, {"k", "up"}, {"/", "filter"}, {"y", "view config"}}
		if m.page == dbPage {
			list = append(list, sc{"enter", "select"})
		}
		if m.query != "" {
			list = append(list, sc{"esc", "clear filter"})
		}
		// Tab and the page it shows.
		if m.page == dbPage {
			list = append(list, sc{"tab", "stores"})
		} else {
			list = append(list, sc{"tab", "databases"})
		}
		list = append(list, sc{"q", "quit"})
	}
	parts := make([]string, len(list))
	for i, s := range list {
		parts[i] = keyStyle.Render(s.key) + " " + dimStyle.Render(s.desc)
	}
	return strings.Join(parts, dimStyle.Render(" • "))
}

// Pick shows the picker on tty and returns the chosen alias, or
// ErrCancelled. stores are listed on the stores screen; version is shown in
// the header. It returns after the terminal is restored. items must not be
// empty.
func Pick(items []Item, stores []Store, version string, tty *os.File) (string, error) {
	m := newModel(items)
	m.stores = stores
	m.version = version
	p := tea.NewProgram(m, tea.WithInput(tty), tea.WithOutput(tty))
	final, err := p.Run()
	if err != nil {
		return "", err
	}
	done := final.(model)
	if done.cancelled || done.chosen == "" {
		return "", ErrCancelled
	}
	return done.chosen, nil
}
