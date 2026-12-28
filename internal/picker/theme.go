package picker

import (
	"image/color"

	"charm.land/lipgloss/v2"
)

// The picker's palette. Only foreground colours are set, apart from the
// selected row's highlight, so the terminal's own background shows through.
// Colours are 24-bit; bubbletea converts them to the nearest colour on
// terminals with fewer.
var (
	pink   = lipgloss.Color("#FF79C6")
	violet = lipgloss.Color("#BD93F9")
	purple = lipgloss.Color("#9D5CFF") // the selected row's background
	cyan   = lipgloss.Color("#8BE9FD")
	green  = lipgloss.Color("#50FA7B")
	yellow = lipgloss.Color("#F1FA8C")
	orange = lipgloss.Color("#FFB86C")
	muted  = lipgloss.Color("#7A88CF") // hints, punctuation, borders
	white  = lipgloss.Color("#F8F8F2")
)

// bannerGradient colours the banner's lines from top to bottom, one colour
// per line; a longer banner repeats the last colour.
var bannerGradient = []color.Color{
	lipgloss.Color("#FF79C6"),
	lipgloss.Color("#E48BEF"),
	lipgloss.Color("#BD93F9"),
	lipgloss.Color("#A3B6FB"),
	lipgloss.Color("#8BE9FD"),
	lipgloss.Color("#7FDBFF"),
}

// Main screen.
var (
	versionStyle  = lipgloss.NewStyle().Foreground(violet)
	headerStyle   = lipgloss.NewStyle().Bold(true).Foreground(pink)
	selectedStyle = lipgloss.NewStyle().Bold(true).Foreground(white).Background(purple)
	dimStyle      = lipgloss.NewStyle().Foreground(muted)
	keyStyle      = lipgloss.NewStyle().Bold(true).Foreground(cyan)
	searchStyle   = lipgloss.NewStyle().Bold(true).Foreground(pink)
	cursorStyle   = lipgloss.NewStyle().Foreground(pink)
	borderStyle   = lipgloss.NewStyle().Foreground(violet)
	positionStyle = lipgloss.NewStyle().Foreground(cyan)
)

// Table columns, for rows that aren't selected: NAME, FAMILY, DATABASE,
// TAGS.
var columnStyles = []lipgloss.Style{
	lipgloss.NewStyle().Bold(true), // the terminal's own text colour, readable on any background
	lipgloss.NewStyle().Foreground(cyan),
	lipgloss.NewStyle().Foreground(orange),
	lipgloss.NewStyle().Foreground(green),
}

// Stores page columns: NAME, KIND.
var storeColumnStyles = []lipgloss.Style{
	lipgloss.NewStyle().Bold(true),
	lipgloss.NewStyle().Foreground(cyan),
}

// Page names in the table box's top border.
var (
	tabActiveStyle = lipgloss.NewStyle().Bold(true).Foreground(pink)
	tabStyle       = lipgloss.NewStyle().Foreground(muted)
)

// Config popup.
var (
	popupStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(pink).
			Padding(0, 1)
	popupTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(pink)
	thumbStyle      = lipgloss.NewStyle().Foreground(pink)
)

// TOML syntax highlighting in the popup.
var (
	tomlHeader  = lipgloss.NewStyle().Bold(true).Foreground(pink)
	tomlKey     = lipgloss.NewStyle().Foreground(cyan)
	tomlString  = lipgloss.NewStyle().Foreground(yellow)
	tomlRef     = lipgloss.NewStyle().Foreground(green)  // a secret-store reference
	tomlLiteral = lipgloss.NewStyle().Foreground(violet) // numbers, booleans, dates
	tomlPunct   = lipgloss.NewStyle().Foreground(muted)
	tomlComment = lipgloss.NewStyle().Italic(true).Foreground(muted)
)
