package ui

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lsxliron/dbx/backend"
	_ "github.com/lsxliron/dbx/backend/all"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/launch"
	_ "github.com/lsxliron/dbx/store/all"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func loadExample(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(filepath.Join("..", "..", "docs", "config.example.toml"),
		backend.DecodeContext{Env: func(string) (string, bool) { return "", false }, Home: "/home/u"})
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	cfg.Path = "/home/u/.config/dbx/config.toml"
	return cfg
}

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

func TestListPlain(t *testing.T) {
	cfg := loadExample(t)
	var b bytes.Buffer
	RenderList(&b, false, Entries(cfg, nil))
	golden(t, "list", b.Bytes())

	b.Reset()
	RenderList(&b, false, Entries(cfg, []string{"test", "nope"}))
	golden(t, "list_tag", b.Bytes())
}

func TestListJSON(t *testing.T) {
	cfg := loadExample(t)
	var b bytes.Buffer
	if err := RenderListJSON(&b, cfg.Path, Entries(cfg, nil)); err != nil {
		t.Fatal(err)
	}
	var got struct {
		SchemaVersion int              `json:"schemaVersion"`
		Unstable      bool             `json:"unstable"`
		ConfigPath    string           `json:"configPath"`
		Entries       []map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 0 || !got.Unstable || got.ConfigPath != cfg.Path || len(got.Entries) != 3 || got.Entries[0]["alias"] != "analytics" {
		t.Errorf("json = %s", b.String())
	}
	for _, leak := range []string{"://", "readonly", "username", "password"} {
		if strings.Contains(b.String(), leak) {
			t.Errorf("JSON contains %q:\n%s", leak, b.String())
		}
	}
	b.Reset()
	if err := RenderListJSON(&b, "/c", nil); err != nil || !strings.Contains(b.String(), `"entries": []`) {
		t.Errorf("empty = %s", b.String())
	}
}

func TestInfo(t *testing.T) {
	cfg := loadExample(t)
	for _, alias := range []string{"mydb1", "analytics", "localdev"} {
		var b bytes.Buffer
		RenderInfo(&b, false, cfg.DBs[alias], cfg.Path)
		golden(t, "info_"+alias, b.Bytes())
	}
}

func TestDryRun(t *testing.T) {
	cfg := loadExample(t)
	removed := launch.RemovedNames([]string{"PGPASSWORD=x", "VAULT_TOKEN=y", "HOME=/h"}, []string{"PG"})
	var b bytes.Buffer
	RenderDryRun(&b, false, launch.Plan(cfg.DBs["mydb1"], []string{"-c", "select 1"}), removed)
	golden(t, "dryrun_mydb1", b.Bytes())

	b.Reset()
	RenderDryRun(&b, false, launch.Plan(cfg.DBs["analytics"], nil), nil)
	golden(t, "dryrun_analytics", b.Bytes())
}

func TestTTYSmoke(t *testing.T) {
	cfg := loadExample(t)
	var b bytes.Buffer
	RenderList(&b, true, Entries(cfg, nil))
	RenderInfo(&b, true, cfg.DBs["mydb1"], cfg.Path)
	RenderDryRun(&b, true, launch.Plan(cfg.DBs["mydb1"], nil), nil)
	out := b.String()
	for _, want := range []string{"ALIAS", "mydb1", "localhost:5432 +1", "<myVault://db/mydb1#password>"} {
		if !strings.Contains(out, want) {
			t.Errorf("TTY output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "[redacted]") {
		t.Errorf("placeholders were formatted as secrets:\n%s", out)
	}
}

func TestShellQuote(t *testing.T) {
	cases := map[string]string{"psql": "psql", "": "''", "a b": "'a b'", "it's": `'it'\''s'`}
	for in, want := range cases {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q", in, got)
		}
	}
}
