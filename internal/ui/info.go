package ui

import (
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/config"
)

// field is one "key: value" line.
type field struct{ key, value string }

func renderFields(w io.Writer, isTTY bool, fields []field) {
	width := 0
	for _, f := range fields {
		width = max(width, len(f.key))
	}
	for _, f := range fields {
		if !isTTY {
			fmt.Fprintf(w, "%s\t%s\n", f.key, f.value)
			continue
		}
		pad := strings.Repeat(" ", width-len(f.key))
		fmt.Fprintf(w, "%s%s  %s\n", keyStyle.Render(f.key), pad, f.value)
	}
}

// credentialText describes a credential without contacting its store.
func credentialText(c config.Credential) string {
	switch {
	case !c.Set:
		return "(none)"
	case !c.IsRef():
		return c.Plain + " (plain)"
	default:
		return fmt.Sprintf("%s (store %s, %s, %s)", c.Ref.String(), c.Store.Name(), c.Store.Kind(), c.Store.Location())
	}
}

func paramsText(params map[string]any) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		var v string
		switch val := params[k].(type) {
		case string:
			v = strconv.Quote(val)
		default:
			v = fmt.Sprint(val)
		}
		parts[i] = k + "=" + v
	}
	return strings.Join(parts, " ")
}

func hostsText(hosts []backend.HostPort) string {
	parts := make([]string, len(hosts))
	for i, h := range hosts {
		parts[i] = h.String()
	}
	return strings.Join(parts, ", ")
}

// RenderInfo writes `dbx info <alias>`. No secret store is contacted.
func RenderInfo(w io.Writer, isTTY bool, db config.DB, configPath string) {
	tags := strings.Join(db.Tags, ", ")
	database := db.Entry.Database()
	if database == "" {
		database = "(client default)"
	}
	renderFields(w, isTTY, []field{
		{"alias", db.Alias},
		{"family", db.Family},
		{"hosts", hostsText(db.Entry.Hosts())},
		{"database", database},
		{"tags", tags},
		{"params", paramsText(db.Entry.Params())},
		{"username", credentialText(db.Username)},
		{"password", credentialText(db.Password)},
		{"config", configPath},
	})
}
