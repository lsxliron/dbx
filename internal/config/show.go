package config

import (
	"bytes"
	"errors"
	"sort"
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/internal/ref"
)

const redacted = "[redacted]"

// Redact returns the config text with every value under a key named exactly
// "password" replaced by "[redacted]", unless it is a string shaped like a
// reference. It doesn't validate. Comments and key order are lost, because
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
	entryKeyOrder = []string{"family", "hosts", "database", "tags", "username", "password", "params"}
	storeKeyOrder = []string{"kind", "url", "mountPath", "kvVersion", "storeDir"}
)

// EntryTOML returns the [db.<alias>] table of a config file as TOML, for the
// picker's config view. Passwords are redacted as in Redact. Comments aren't
// kept, because the table is decoded and written out again; tables nested in
// the entry, such as params, are written inline.
func EntryTOML(raw []byte, alias string) (string, error) {
	return tableTOML(raw, "db", alias, entryKeyOrder)
}

// StoreTOML returns the [secretStore.<name>] table of a config file as TOML,
// for the picker's config view, written the same way as EntryTOML.
func StoreTOML(raw []byte, name string) (string, error) {
	return tableTOML(raw, "secretStore", name, storeKeyOrder)
}

// tableTOML writes the [<section>.<name>] table, with the keys in order
// first.
func tableTOML(raw []byte, section, name string, order []string) (string, error) {
	var tree map[string]any
	if _, err := toml.Decode(string(raw), &tree); err != nil {
		return "", errors.New("the config file doesn't parse")
	}
	tables, _ := tree[section].(map[string]any)
	entry, ok := tables[name].(map[string]any)
	if !ok {
		return "", errors.New("no such entry")
	}
	redactTree(entry)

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
