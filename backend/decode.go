package backend

import (
	"fmt"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/internal/problem"
)

// Table decodes a primitive into a map, keeping keys exactly as written.
func Table(md toml.MetaData, raw toml.Primitive) (map[string]any, error) {
	var m map[string]any
	if err := md.PrimitiveDecode(raw, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// DecodeHosts reads the required "hosts" array of a [db.<alias>] table.
func DecodeHosts(where string, m map[string]any) ([]HostPort, []problem.Problem) {
	v, ok := m["hosts"]
	if !ok {
		return nil, []problem.Problem{problem.Errorf(where, "is required: a list such as [\"localhost:5432\"]")}
	}
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil, []problem.Problem{problem.Errorf(where, "must be a list with at least one \"host\" or \"host:port\"")}
	}
	var hosts []HostPort
	var probs []problem.Problem
	for i, item := range arr {
		s, ok := item.(string)
		if !ok {
			probs = append(probs, problem.Errorf(fmt.Sprintf("%s[%d]", where, i), "must be a string"))
			continue
		}
		hp, err := ParseHostPort(s)
		if err != nil {
			probs = append(probs, problem.Errorf(fmt.Sprintf("%s[%d]", where, i), "%v", err))
			continue
		}
		hosts = append(hosts, hp)
	}
	return hosts, probs
}

// DecodeString reads an optional string field.
func DecodeString(where string, m map[string]any, key string) (string, []problem.Problem) {
	v, ok := m[key]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", []problem.Problem{problem.Errorf(where, "must be a string")}
	}
	return s, nil
}

// ParamRules describes what a family accepts in params.
type ParamRules struct {
	AllowBool bool
	Reserved  []string            // compared after Normalize
	Normalize func(string) string // nil means strings.ToLower
}

// DecodeParams reads the optional "params" table.
func DecodeParams(where string, m map[string]any, rules ParamRules) (map[string]any, []problem.Problem) {
	v, ok := m["params"]
	if !ok {
		return map[string]any{}, nil
	}
	params, ok := v.(map[string]any)
	if !ok {
		return nil, []problem.Problem{problem.Errorf(where, "must be a table, such as { sslmode = \"require\" }")}
	}
	norm := rules.Normalize
	if norm == nil {
		norm = strings.ToLower
	}
	reserved := map[string]bool{}
	for _, r := range rules.Reserved {
		reserved[norm(r)] = true
	}
	var probs []problem.Problem
	out := map[string]any{}
	for _, k := range sortedKeys(params) {
		kw := where + "." + k
		if k == "" || strings.ContainsAny(k, "= \t\r\n\v\f\x00") {
			probs = append(probs, problem.Errorf(where, "parameter name %q must be non-empty and contain no whitespace, '=' or NUL", k))
			continue
		}
		if reserved[norm(k)] {
			probs = append(probs, problem.Errorf(kw, "is reserved: dbx sets it from the entry's own fields (reserved: %s)", strings.Join(rules.Reserved, ", ")))
			continue
		}
		switch val := params[k].(type) {
		case string, int64:
			out[k] = val
		case bool:
			if !rules.AllowBool {
				probs = append(probs, problem.Errorf(kw, "must be a string or an integer"))
				continue
			}
			out[k] = val
		default:
			if rules.AllowBool {
				probs = append(probs, problem.Errorf(kw, "must be a string, an integer, or a boolean"))
			} else {
				probs = append(probs, problem.Errorf(kw, "must be a string or an integer"))
			}
		}
	}
	return out, probs
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// SortedParamKeys returns the keys of params in a stable order.
func SortedParamKeys(params map[string]any) []string { return sortedKeys(params) }
