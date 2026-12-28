package config

import (
	"bytes"
	"errors"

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
