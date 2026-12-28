// Package ui renders command output: lipgloss tables and styles when stdout
// is a terminal, plain tab-separated text when it isn't.
package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"charm.land/lipgloss/v2/table"

	"github.com/lsxliron/dbx/internal/config"
)

var (
	headerStyle = lipgloss.NewStyle().Bold(true)
	keyStyle    = lipgloss.NewStyle().Bold(true)
	dimStyle    = lipgloss.NewStyle().Faint(true)
	borderStyle = lipgloss.NewStyle().Faint(true)
)

// ListEntry is one row of `dbx list`. It has no credential fields.
type ListEntry struct {
	Alias    string   `json:"alias"`
	Family   string   `json:"family"`
	Hosts    []string `json:"hosts"`
	Database string   `json:"database"`
	Tags     []string `json:"tags"`
}

// Entries returns the config's entries sorted by alias, keeping those with
// any of tags (all of them when tags is empty).
func Entries(cfg *config.Config, tags []string) []ListEntry {
	var out []ListEntry
	for _, db := range cfg.DBs {
		if len(tags) > 0 && !slices.ContainsFunc(tags, func(t string) bool { return slices.Contains(db.Tags, t) }) {
			continue
		}
		e := ListEntry{Alias: db.Alias, Family: db.Family, Database: db.Entry.Database(), Tags: db.Tags, Hosts: []string{}}
		if e.Tags == nil {
			e.Tags = []string{}
		}
		for _, h := range db.Entry.Hosts() {
			e.Hosts = append(e.Hosts, h.String())
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Alias < out[j].Alias })
	return out
}

func hostsCell(hosts []string) string {
	switch len(hosts) {
	case 0:
		return ""
	case 1:
		return hosts[0]
	default:
		return hosts[0] + " +" + strconv.Itoa(len(hosts)-1)
	}
}

// RenderList writes the `dbx list` table.
func RenderList(w io.Writer, isTTY bool, entries []ListEntry) {
	headers := []string{"ALIAS", "FAMILY", "HOSTS", "DATABASE", "TAGS"}
	rows := make([][]string, len(entries))
	for i, e := range entries {
		rows[i] = []string{e.Alias, e.Family, hostsCell(e.Hosts), e.Database, strings.Join(e.Tags, ",")}
	}
	if !isTTY {
		fmt.Fprintln(w, strings.Join(headers, "\t"))
		for _, r := range rows {
			fmt.Fprintln(w, strings.Join(r, "\t"))
		}
		return
	}
	t := table.New().
		Border(lipgloss.HiddenBorder()).
		BorderStyle(borderStyle).
		BorderTop(false).BorderBottom(false).BorderLeft(false).BorderRight(false).
		BorderHeader(false).BorderColumn(false).
		Headers(headers...).
		Rows(rows...).
		StyleFunc(func(row, _ int) lipgloss.Style {
			s := lipgloss.NewStyle().PaddingRight(2)
			if row == table.HeaderRow {
				return s.Inherit(headerStyle)
			}
			return s
		})
	fmt.Fprintln(w, t.String())
}

type listJSON struct {
	SchemaVersion int         `json:"schemaVersion"`
	Unstable      bool        `json:"unstable"`
	ConfigPath    string      `json:"configPath"`
	Entries       []ListEntry `json:"entries"`
}

// RenderListJSON writes the unstable JSON form of `dbx list`.
func RenderListJSON(w io.Writer, path string, entries []ListEntry) error {
	if entries == nil {
		entries = []ListEntry{}
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(listJSON{SchemaVersion: 0, Unstable: true, ConfigPath: path, Entries: entries})
}
