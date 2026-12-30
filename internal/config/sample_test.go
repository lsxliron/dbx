package config

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/store"
)

// commentedOption matches a commented-out table header or setting: "# [x]"
// or "# key = value". Explanations never start with "[" or "word =".
var commentedOption = regexp.MustCompile(`^# (\[[^\]]+\]|[A-Za-z][A-Za-z0-9_]* = .*)$`)

// option matches a table header or setting, commented out or not.
var option = regexp.MustCompile(`^(# )?(\[[^\]]+\]|[A-Za-z][A-Za-z0-9_]* = .*)$`)

// uncommentAll turns every commented-out option of the sample on.
func uncommentAll(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if commentedOption.MatchString(l) {
			lines[i] = strings.TrimPrefix(l, "# ")
		}
	}
	return strings.Join(lines, "\n")
}

func TestSampleLoads(t *testing.T) {
	cfg, err := Parse("/c.toml", Sample(), dc(nil))
	if err != nil {
		t.Fatalf("the sample doesn't load: %v", err)
	}
	if len(cfg.DBs) != 1 || len(cfg.Stores) != 0 || len(cfg.Warnings) != 0 {
		t.Errorf("DBs %v, stores %v, warnings %v", cfg.DBs, cfg.Stores, cfg.Warnings)
	}
	db, ok := cfg.DBs["local"]
	if !ok || db.Family != "postgres" || len(db.Entry.Hosts()) != 1 || db.Entry.Hosts()[0].String() != "localhost:5432" {
		t.Errorf("db.local = %+v", db)
	}
	// Sample returns a copy.
	s := Sample()
	s[0] = 'X'
	if Sample()[0] == 'X' {
		t.Error("Sample returned its own buffer")
	}
}

// TestSampleUncommented checks every commented-out option is spelled right
// and valid: with all of them on, the sample still loads.
func TestSampleUncommented(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"config.toml": uncommentAll(string(Sample())),
		"dev.toml":    "",
	})
	cfg, err := Load(filepath.Join(dir, "config.toml"), backendDC(t.TempDir()))
	if err != nil {
		t.Fatalf("the sample with every option on doesn't load: %v", err)
	}
	if len(cfg.Stores) != 2 || !cfg.DBs["local"].Password.IsRef() {
		t.Errorf("stores %v, password %+v", cfg.Stores, cfg.DBs["local"].Password)
	}
	// The only warning is the glob matching no files.
	for _, w := range cfg.Warnings {
		if !strings.Contains(w.Msg, "matches no files") {
			t.Errorf("warning: %v", w)
		}
	}
}

// TestSampleCoversEveryKey checks the sample shows every setting dbx reads,
// including each store kind's and each family's own keys.
func TestSampleCoversEveryKey(t *testing.T) {
	var tree map[string]any
	if _, err := toml.Decode(uncommentAll(string(Sample())), &tree); err != nil {
		t.Fatal(err)
	}
	table := func(path ...string) map[string]any {
		m := tree
		for _, p := range path {
			m, _ = m[p].(map[string]any)
		}
		return m
	}
	need := func(where string, m map[string]any, keys []string) {
		for _, k := range keys {
			if _, ok := m[k]; !ok {
				t.Errorf("the sample lacks %s.%s", where, k)
			}
		}
	}
	for _, k := range topKeys {
		if _, ok := tree[k]; !ok {
			t.Errorf("the sample lacks [%s]", k)
		}
	}
	need("imports", table("imports"), importKeys)
	need("log", table("log"), logKeys)
	need("rex", table("rex"), rexKeys)

	need("db.local", table("db", "local"), dbKeys)
	// A database of every family, with all its keys.
	for _, f := range backend.Names() {
		b, _ := backend.Lookup(f)
		found := false
		for alias, v := range table("db") {
			if m, _ := v.(map[string]any); m["family"] == f {
				found = true
				need("db."+alias, m, b.Keys())
			}
		}
		if !found && f != "clickhouse" {
			t.Errorf("the sample has no %s database", f)
		}
	}
	// ClickHouse takes the same keys as PostgreSQL: db.local shows them.
	ch, _ := backend.Lookup("clickhouse")
	need("db.local (clickhouse)", table("db", "local"), ch.Keys())
	// A store of every kind, with all its keys.
	for _, kind := range store.Names() {
		st, _ := store.Lookup(kind)
		found := false
		for name, v := range table("secretStore") {
			if m, _ := v.(map[string]any); m["kind"] == kind {
				found = true
				need("secretStore."+name, m, append(append([]string(nil), storeKeys...), st.Keys()...))
			}
		}
		if !found {
			t.Errorf("the sample has no %s store", kind)
		}
	}
	// Every family named in the family comment.
	text := string(Sample())
	for _, f := range backend.Names() {
		if !strings.Contains(text, `"`+f+`"`) {
			t.Errorf("the sample doesn't mention family %q", f)
		}
	}
}

// TestSampleExplainsEveryOption checks each setting, on or commented out,
// has an explanation on the line above it, and that the only settings on
// are the sample database's.
func TestSampleExplainsEveryOption(t *testing.T) {
	lines := strings.Split(string(Sample()), "\n")
	var on []string
	for i, l := range lines {
		if !option.MatchString(l) || strings.Contains(l, "[") && strings.HasPrefix(strings.TrimPrefix(l, "# "), "[") {
			continue // not a setting, or a table header
		}
		prev := lines[i-1]
		if !strings.HasPrefix(prev, "# ") || option.MatchString(prev) {
			t.Errorf("line %d, %q, has no explanation above it (%q)", i+1, l, prev)
		}
		if !strings.HasPrefix(l, "# ") {
			on = append(on, strings.SplitN(l, " ", 2)[0])
		}
	}
	if want := []string{"family", "hosts", "database", "username"}; !slices.Equal(on, want) {
		t.Errorf("settings on = %v, want %v", on, want)
	}
	// The file ends with a newline and has no trailing spaces.
	if !strings.HasSuffix(string(Sample()), "\n") {
		t.Error("no final newline")
	}
	for i, l := range lines {
		if strings.TrimRight(l, " \t") != l {
			t.Errorf("line %d has trailing space", i+1)
		}
	}
}
