package picker

import (
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
)

// TOML syntax colours, from the terminal's 16-colour palette.
var (
	tomlHeader  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	tomlKey     = lipgloss.NewStyle().Foreground(lipgloss.Color("4"))
	tomlString  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	tomlRef     = lipgloss.NewStyle().Foreground(lipgloss.Color("3")) // a secret-store reference
	tomlLiteral = lipgloss.NewStyle().Foreground(lipgloss.Color("5")) // numbers, booleans, dates
	tomlPunct   = lipgloss.NewStyle().Faint(true)
	tomlComment = lipgloss.NewStyle().Faint(true).Italic(true)
)

// highlightTOML colours one line of TOML. It is a display aid, not a parser:
// anything it doesn't recognise is left plain.
func highlightTOML(line string) string {
	trimmed := strings.TrimSpace(line)
	switch {
	case trimmed == "":
		return line
	case strings.HasPrefix(trimmed, "#"):
		return tomlComment.Render(line)
	case strings.HasPrefix(trimmed, "["):
		// A table header, possibly followed by a comment.
		head, comment := splitComment(line)
		return tomlHeader.Render(head) + comment
	}
	return highlightTokens(line, true)
}

// splitComment splits a header line at a '#' outside quotes, styling the
// comment.
func splitComment(line string) (string, string) {
	inQuote := rune(0)
	for i, r := range line {
		switch {
		case inQuote != 0 && r == inQuote:
			inQuote = 0
		case inQuote == 0 && (r == '"' || r == '\''):
			inQuote = r
		case inQuote == 0 && r == '#':
			return line[:i], tomlComment.Render(line[i:])
		}
	}
	return line, ""
}

// highlightTokens colours keys, strings, literals and punctuation. expectKey
// is true where a key may start: the start of the line and after '{' or ','
// in an inline table.
func highlightTokens(s string, expectKey bool) string {
	var b strings.Builder
	rs := []rune(s)
	depth := 0 // inline-table depth; keys only appear at the line start or inside { }
	for i := 0; i < len(rs); {
		r := rs[i]
		switch {
		case unicode.IsSpace(r):
			b.WriteRune(r)
			i++
		case r == '#':
			b.WriteString(tomlComment.Render(string(rs[i:])))
			return b.String()
		case r == '"' || r == '\'':
			j := stringEnd(rs, i)
			text := string(rs[i:j])
			switch {
			case expectKey:
				b.WriteString(tomlKey.Render(text))
			case strings.Contains(text, "://"):
				b.WriteString(tomlRef.Render(text))
			default:
				b.WriteString(tomlString.Render(text))
			}
			i = j
		case r == '=':
			b.WriteString(tomlPunct.Render("="))
			expectKey = false
			i++
		case r == '{':
			depth++
			b.WriteString(tomlPunct.Render("{"))
			expectKey = true
			i++
		case r == '}':
			depth--
			b.WriteString(tomlPunct.Render("}"))
			i++
		case r == ',':
			b.WriteString(tomlPunct.Render(","))
			expectKey = depth > 0
			i++
		case r == '[' || r == ']':
			b.WriteString(tomlPunct.Render(string(r)))
			i++
		default:
			j := i
			for j < len(rs) && !unicode.IsSpace(rs[j]) && !strings.ContainsRune("=,{}[]#\"'", rs[j]) {
				j++
			}
			if j == i {
				j = i + 1
			}
			word := string(rs[i:j])
			if expectKey {
				b.WriteString(tomlKey.Render(word))
			} else {
				b.WriteString(tomlLiteral.Render(word))
			}
			i = j
		}
	}
	return b.String()
}

// stringEnd returns the index just past the string starting at rs[i],
// honouring backslash escapes in basic (double-quoted) strings. An
// unterminated string runs to the end of the line.
func stringEnd(rs []rune, i int) int {
	quote := rs[i]
	for j := i + 1; j < len(rs); j++ {
		if quote == '"' && rs[j] == '\\' {
			j++
			continue
		}
		if rs[j] == quote {
			return j + 1
		}
	}
	return len(rs)
}
