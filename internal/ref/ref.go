// Package ref implements the reference grammar: <store>://<path>[#field].
//
// Parsing is deliberately strict: no whitespace trimming and no
// percent-decoding. Error messages describe the rule that failed and never
// include the input, because a pasted password may look like a reference.
package ref

import (
	"errors"
	"regexp"
	"strings"
)

var nameRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var looksRE = regexp.MustCompile(`^[A-Za-z0-9_-]+://`)

// ValidName reports whether s is a valid store or alias name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// IsReference reports whether s should be treated as a reference.
func IsReference(s string) bool { return strings.Contains(s, "://") }

// LooksLikeRef reports whether s has the shape of a reference, for
// redaction. It doesn't check that the store exists.
func LooksLikeRef(s string) bool { return looksRE.MatchString(s) }

// Split splits s on the first "://".
func Split(s string) (store, rest string, err error) {
	i := strings.Index(s, "://")
	if i < 0 {
		return "", "", errors.New("not a reference: expected <store>://<path>")
	}
	store, rest = s[:i], s[i+3:]
	if store == "" {
		return "", "", errors.New("the store name before :// is empty")
	}
	if !nameRE.MatchString(store) {
		return "", "", errors.New("the store name before :// may contain only letters, digits, '_' and '-'")
	}
	return store, rest, nil
}

// CheckPath enforces the path rules: not empty, no leading or trailing '/',
// no empty, '.' or '..' segments, and no '#'.
func CheckPath(p string) error {
	switch {
	case p == "":
		return errors.New("the path is empty")
	case strings.Contains(p, "#"):
		return errors.New("the path may not contain '#'")
	case strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/"):
		return errors.New("the path may not start or end with '/'")
	}
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "":
			return errors.New("the path has an empty segment ('//')")
		case ".", "..":
			return errors.New("the path may not contain '.' or '..' segments")
		}
	}
	return nil
}

// SplitField splits rest on the first '#'.
func SplitField(rest string) (path, field string, hasField bool) {
	i := strings.Index(rest, "#")
	if i < 0 {
		return rest, "", false
	}
	return rest[:i], rest[i+1:], true
}

// CheckField requires a non-empty field without '#'.
func CheckField(f string) error {
	switch {
	case f == "":
		return errors.New("the field after '#' is empty")
	case strings.Contains(f, "#"):
		return errors.New("the field may not contain '#'")
	}
	return nil
}
