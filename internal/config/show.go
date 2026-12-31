package config

import (
	"bytes"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"

	"github.com/lsxliron/dbx/internal/ref"
)

const redacted = "[redacted]"

// Redact returns the config text with every value under a key named exactly
// "password" replaced by "[redacted]", unless it is a string shaped like a
// reference, and the credentials in a URL under a key named "url" (such as
// mongodb://user:pass@host) replaced by "[redacted]". It doesn't validate. Comments and key order are lost, because
// the text is decoded and re-encoded.
//
// On a parse error it returns no output, only the error's line and column:
// the library's message can quote the broken text.
func Redact(raw []byte) (out []byte, line, col int, err error) {
	var tree map[string]any
	if _, err := toml.Decode(string(raw), &tree); err != nil {
		var pe toml.ParseError
		if errors.As(err, &pe) {
			return nil, pe.Position.Line, pe.Position.Col, errors.New("syntax error")
		}
		return nil, 0, 0, errors.New("invalid TOML")
	}
	redactTree(tree)
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(tree); err != nil {
		return nil, 0, 0, errors.New("can't re-encode the config")
	}
	return buf.Bytes(), 0, 0, nil
}

func redactTree(m map[string]any) {
	for k, v := range m {
		if s, ok := v.(string); ok && k == "url" {
			m[k] = redactURL(s)
			continue
		}
		if k == "password" {
			if s, ok := v.(string); ok && ref.LooksLikeRef(s) {
				continue
			}
			m[k] = redacted
			continue
		}
		redactValue(v)
	}
}

// redactURL replaces the user information of scheme://user:pass@host...
// with "[redacted]", and the value of each option backend.SecretURLOption
// names. It cuts at the last "@", so a password holding "@" is hidden whole.
// When that "@" comes after a "/" or "?", everything after the scheme is
// hidden. A string with no "://" is returned as it is.
func redactURL(s string) string {
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || scheme == "" {
		return s
	}
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		// An "@" after the hosts end, in a password holding "/" or "?" or in
		// an option, leaves no safe place to cut: hide everything.
		if boundary := strings.IndexAny(rest, "/?"); boundary >= 0 && at >= boundary {
			return scheme + "://" + redacted
		}
		rest = redacted + rest[at:]
	}
	base, query, ok := strings.Cut(rest, "?")
	if !ok {
		return scheme + "://" + rest
	}
	opts := strings.Split(query, "&")
	for i, o := range opts {
		name, value, _ := strings.Cut(o, "=")
		n, err1 := url.QueryUnescape(name)
		v, err2 := url.QueryUnescape(value)
		// An option that doesn't decode is hidden too: it can't be checked.
		if err1 != nil || err2 != nil || backend.SecretURLOption(n, v) {
			opts[i] = name + "=" + redacted
		}
	}
	return scheme + "://" + base + "?" + strings.Join(opts, "&")
}

func redactValue(v any) {
	switch val := v.(type) {
	case map[string]any:
		redactTree(val)
	case []map[string]any:
		for _, t := range val {
			redactTree(t)
		}
	case []any:
		for _, item := range val {
			redactValue(item)
		}
	}
}

// entryKeyOrder and storeKeyOrder are the orders EntryTOML and StoreTOML
// write the usual keys in; any other key follows, sorted.
var (
	entryKeyOrder = []string{"family", "hosts", "url", "database", "tags", "username", "password", "params"}
	storeKeyOrder = []string{"kind", "url", "mountPath", "kvVersion", "storeDir"}
)

// Tables is one config file, decoded once, for the picker's config views:
// the picker shows every entry and store, and decoding the file again for
// each of them would cost a full decode per entry. Passwords are redacted
// as in Redact.
type Tables struct {
	tree map[string]any
}

// ParseTables decodes a config file for Entry and Store.
func ParseTables(raw []byte) (*Tables, error) {
	var tree map[string]any
	if _, err := toml.Decode(string(raw), &tree); err != nil {
		return nil, errors.New("the config file doesn't parse")
	}
	redactTree(tree)
	return &Tables{tree: tree}, nil
}

// Entry returns the file's [db.<alias>] table as TOML. Comments aren't
// kept, because the table is decoded and written out again; tables nested
// in the entry, such as params, are written inline.
func (t *Tables) Entry(alias string) (string, error) {
	return t.table("db", alias, entryKeyOrder)
}

// Store returns the file's [secretStore.<name>] table as TOML, written the
// same way as Entry.
func (t *Tables) Store(name string) (string, error) {
	return t.table("secretStore", name, storeKeyOrder)
}

// EntryTOML is ParseTables, then Entry: for one entry only.
func EntryTOML(raw []byte, alias string) (string, error) {
	t, err := ParseTables(raw)
	if err != nil {
		return "", err
	}
	return t.Entry(alias)
}

// StoreTOML is ParseTables, then Store: for one store only.
func StoreTOML(raw []byte, name string) (string, error) {
	t, err := ParseTables(raw)
	if err != nil {
		return "", err
	}
	return t.Store(name)
}

// table writes the [<section>.<name>] table, with the keys in order first.
func (t *Tables) table(section, name string, order []string) (string, error) {
	tables, _ := t.tree[section].(map[string]any)
	entry, ok := tables[name].(map[string]any)
	if !ok {
		return "", errors.New("no such entry")
	}

	keys := make([]string, 0, len(entry))
	for _, k := range order {
		if _, ok := entry[k]; ok {
			keys = append(keys, k)
		}
	}
	var rest []string
	for k := range entry {
		if !contains(order, k) {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	keys = append(keys, rest...)

	var b strings.Builder
	b.WriteString("[" + section + "." + tomlKey(name) + "]\n")
	for _, k := range keys {
		v, err := tomlValue(entry[k])
		if err != nil {
			return "", err
		}
		b.WriteString(tomlKey(k) + " = " + v + "\n")
	}
	return b.String(), nil
}

// tomlKey writes a key bare when it can be, quoted otherwise.
func tomlKey(k string) string {
	if k != "" && ref.ValidName(k) {
		return k
	}
	return strconv.Quote(k)
}

// tomlValue writes one value. Tables are written inline.
func tomlValue(v any) (string, error) {
	switch val := v.(type) {
	case map[string]any:
		if len(val) == 0 {
			return "{}", nil
		}
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, len(keys))
		for i, k := range keys {
			s, err := tomlValue(val[k])
			if err != nil {
				return "", err
			}
			parts[i] = tomlKey(k) + " = " + s
		}
		return "{ " + strings.Join(parts, ", ") + " }", nil
	case []map[string]any:
		parts := make([]string, len(val))
		for i, t := range val {
			s, err := tomlValue(t)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	case []any:
		parts := make([]string, len(val))
		for i, item := range val {
			s, err := tomlValue(item)
			if err != nil {
				return "", err
			}
			parts[i] = s
		}
		return "[" + strings.Join(parts, ", ") + "]", nil
	default:
		// Scalars: let the encoder write them, so strings are escaped the
		// TOML way.
		var buf bytes.Buffer
		if err := toml.NewEncoder(&buf).Encode(map[string]any{"v": val}); err != nil {
			return "", errors.New("can't write a value")
		}
		return strings.TrimSpace(strings.TrimPrefix(buf.String(), "v = ")), nil
	}
}
