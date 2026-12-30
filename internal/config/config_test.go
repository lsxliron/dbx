package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lsxliron/dbx/backend"
	_ "github.com/lsxliron/dbx/backend/all"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/problem"
	_ "github.com/lsxliron/dbx/store/all"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func dc(env map[string]string) backend.DecodeContext {
	return backend.DecodeContext{Env: envOf(env), Home: "/home/u"}
}

// ---- Locate ----

func TestLocate(t *testing.T) {
	existing := map[string]bool{}
	exists := func(p string) bool { return existing[p] }
	tests := []struct {
		name    string
		flag    string
		env     map[string]string
		present []string
		want    string
		code    int
		checked int
	}{
		{"flag wins", "/x/c.toml", map[string]string{"DBX_CONFIG_HOME": "/d"}, []string{"/x/c.toml", "/d/config.toml"}, "/x/c.toml", 0, 1},
		{"flag missing", "/x/c.toml", nil, []string{"/home/u/.config/dbx/config.toml"}, "", exitcode.NoConfig, 1},
		{"DBX_CONFIG_HOME", "", map[string]string{"DBX_CONFIG_HOME": "/d", "XDG_CONFIG_HOME": "/xdg"}, []string{"/d/config.toml", "/xdg/dbx/config.toml"}, "/d/config.toml", 0, 1},
		{"DBX_CONFIG_HOME missing file", "", map[string]string{"DBX_CONFIG_HOME": "/d"}, []string{"/home/u/.config/dbx/config.toml"}, "", exitcode.NoConfig, 1},
		{"DBX_CONFIG_HOME empty is unset", "", map[string]string{"DBX_CONFIG_HOME": ""}, []string{"/home/u/.config/dbx/config.toml"}, "/home/u/.config/dbx/config.toml", 0, 1},
		{"DBX_CONFIG_HOME relative", "", map[string]string{"DBX_CONFIG_HOME": "rel"}, nil, "", exitcode.Config, 0},
		{"XDG used", "", map[string]string{"XDG_CONFIG_HOME": "/xdg"}, []string{"/xdg/dbx/config.toml", "/home/u/.config/dbx/config.toml"}, "/xdg/dbx/config.toml", 0, 1},
		{"XDG missing falls through", "", map[string]string{"XDG_CONFIG_HOME": "/xdg"}, []string{"/home/u/.config/dbx/config.toml"}, "/home/u/.config/dbx/config.toml", 0, 2},
		{"XDG relative ignored", "", map[string]string{"XDG_CONFIG_HOME": "xdg"}, []string{"xdg/dbx/config.toml", "/home/u/.config/dbx/config.toml"}, "/home/u/.config/dbx/config.toml", 0, 1},
		{"XDG empty ignored", "", map[string]string{"XDG_CONFIG_HOME": ""}, []string{"/home/u/.config/dbx/config.toml"}, "/home/u/.config/dbx/config.toml", 0, 1},
		{"nothing found", "", map[string]string{"XDG_CONFIG_HOME": "/xdg"}, nil, "", exitcode.NoConfig, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clear(existing)
			for _, p := range tt.present {
				existing[p] = true
			}
			got, checked, err := Locate(tt.flag, envOf(tt.env), "/home/u", exists)
			if exitcode.CodeOf(err) != tt.code || got != tt.want || len(checked) != tt.checked {
				t.Fatalf("got %q %v %v (code %d)", got, checked, err, exitcode.CodeOf(err))
			}
			if err != nil && tt.code == exitcode.NoConfig {
				for _, c := range checked {
					if !strings.Contains(err.Error(), c) {
						t.Errorf("error %q doesn't list %q", err, c)
					}
				}
			}
		})
	}
}

// ---- Load ----

func problemsOf(t *testing.T, err error) []problem.Problem {
	t.Helper()
	if exitcode.CodeOf(err) != exitcode.Config {
		t.Fatalf("err = %v (code %d), want a config error", err, exitcode.CodeOf(err))
	}
	var pe *ProblemsError
	if !errors.As(err, &pe) {
		t.Fatalf("err %v has no ProblemsError", err)
	}
	return pe.Problems
}

func mustFail(t *testing.T, text string, env map[string]string, wants ...string) []problem.Problem {
	t.Helper()
	_, err := Parse("/c.toml", []byte(text), dc(env))
	probs := problemsOf(t, err)
	all := strings.Join(FormatAll("/c.toml", probs), "\n")
	for _, w := range wants {
		if !strings.Contains(all, w) {
			t.Errorf("problems don't contain %q:\n%s", w, all)
		}
	}
	return probs
}

func mustLoad(t *testing.T, text string, env map[string]string) *Config {
	t.Helper()
	cfg, err := Parse("/c.toml", []byte(text), dc(env))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return cfg
}

func TestExampleConfigLoads(t *testing.T) {
	cfg, err := Load(filepath.Join("..", "..", "docs", "config.example.toml"), dc(nil))
	if err != nil {
		t.Fatalf("example config: %v", err)
	}
	if len(cfg.DBs) != 3 || len(cfg.Stores) != 2 || len(cfg.Warnings) != 0 {
		t.Errorf("dbs %d stores %d warnings %v", len(cfg.DBs), len(cfg.Stores), cfg.Warnings)
	}
	m := cfg.DBs["mydb1"]
	if m.Family != "postgres" || !m.Username.IsRef() || m.Username.Ref.String() != "myVault://db/mydb1#username" ||
		m.Password.Store.Name() != "myVault" || len(m.Tags) != 2 || m.Entry.Database() != "myPgDatabase" {
		t.Errorf("mydb1 = %+v", m)
	}
	a := cfg.DBs["analytics"]
	if a.Username.Plain != "readonly" || a.Username.IsRef() || a.Password.Store.Kind() != "pass" {
		t.Errorf("analytics = %+v", a)
	}
	if l := cfg.DBs["localdev"]; l.Password.Set {
		t.Errorf("localdev has a password: %+v", l)
	}
	if cfg.Rex.Placement != "right" || cfg.Rex.Ratio != 0.5 || !cfg.Rex.Focus || cfg.Log.Level != "info" {
		t.Errorf("defaults: %+v %+v", cfg.Rex, cfg.Log)
	}
}

func TestDefaults(t *testing.T) {
	cfg := mustLoad(t, "", nil)
	want := RexConfig{OpenInNewBlock: false, Placement: "right", Ratio: 0.5, Focus: true, LabelWithAlias: true}
	if cfg.Rex != want || cfg.Log.Level != "info" || cfg.Log.File != "" || len(cfg.DBs) != 0 {
		t.Errorf("defaults = %+v %+v", cfg.Rex, cfg.Log)
	}
}

func TestTopLevelValues(t *testing.T) {
	cfg := mustLoad(t, `
[log]
level = "debug"
file = "~/logs/dbx.log"
[rex]
openInNewBlock = true
placement = "window"
ratio = 0.3
focus = false
labelWithAlias = false
`, nil)
	if cfg.Log.Level != "debug" || cfg.Log.File != "/home/u/logs/dbx.log" {
		t.Errorf("log = %+v", cfg.Log)
	}
	want := RexConfig{OpenInNewBlock: true, Placement: "window", Ratio: 0.3}
	if cfg.Rex != want {
		t.Errorf("rex = %+v", cfg.Rex)
	}
	mustFail(t, "[log]\nlevel = \"trace\"", nil, "log.level: must be one of debug, info, warn, error")
	mustFail(t, "[log]\nfile = \"logs/dbx.log\"", nil, "log.file: must be an absolute path")
	mustFail(t, "[rex]\nplacement = \"left\"", nil, "rex.placement: must be one of right, below, window")
	mustFail(t, "[rex]\nratio = 1.0", nil, "rex.ratio")
	mustFail(t, "[rex]\nratio = 0", nil, "rex.ratio")
	// TOML has nan and inf; neither is between 0 and 1.
	for _, v := range []string{"nan", "+nan", "-nan", "inf", "-inf"} {
		mustFail(t, "[rex]\nratio = "+v, nil, "rex.ratio")
	}
	mustFail(t, "[rex]\nfocus = \"yes\"", nil, "rex.focus: must be true or false")
}

func TestUnknownKeys(t *testing.T) {
	mustFail(t, `
[secretStore.v]
kind = "vault"
mountpath = "secret"
url = "http://x"
`, nil, `secretStore.v.mountpath: unknown key "mountpath"; did you mean "mountPath"?`)

	mustFail(t, `
[db.x]
family = "postgres"
hosts = ["h"]
databse = "d"
`, nil, `db.x.databse: unknown key "databse"; did you mean "database"?`)

	mustFail(t, "[logs]\nlevel = \"info\"", nil, `unknown key "logs"; did you mean "log"?`)
	mustFail(t, "[rex]\nzzzzzzzz = 1", nil, `rex.zzzzzzzz: unknown key "zzzzzzzz"; valid keys:`)

	// params subkeys use the client's names and aren't checked.
	mustLoad(t, `
[db.x]
family = "postgres"
hosts = ["h"]
params = { sslmode = "require", application_name = "dbx", Weird_Key = "x" }
`, nil)
}

func TestUnknownFamilyAndKind(t *testing.T) {
	probs := mustFail(t, `
[secretStore.s]
kind = "keychain"
whatever = 1
[db.x]
family = "mysql"
hosts = ["h"]
`, nil,
		`secretStore.s.kind: unknown kind "keychain"; one of: pass, vault`,
		`db.x.family: unknown family "mysql"; one of: clickhouse, mongodb, postgres`)
	for _, p := range probs {
		if strings.Contains(p.Where, "hosts") {
			t.Errorf("family keys checked for an unknown family: %+v", p)
		}
	}
	mustFail(t, "[db.x]\nhosts = [\"h\"]", nil, "db.x.family: is required")
}

func TestBadNames(t *testing.T) {
	mustFail(t, "[db.\"my.db\"]\nfamily = \"postgres\"\nhosts = [\"h\"]", nil, "aliases may contain only")
	mustFail(t, "[secretStore.\"my store\"]\nkind = \"pass\"", nil, "store names may contain only")
}

func TestCredentials(t *testing.T) {
	const marker = "hunter2-MARKER"
	probs := mustFail(t, `
[secretStore.v]
kind = "vault"
url = "http://x"
mountPath = "secret"
[db.x]
family = "postgres"
hosts = ["h"]
password = "`+marker+`"
`, nil, "db.x.password: must be a reference")
	for _, line := range FormatAll("/c.toml", probs) {
		if strings.Contains(line, marker) {
			t.Errorf("problem echoes the password: %s", line)
		}
	}

	mustFail(t, `
[secretStore.v]
kind = "vault"
url = "http://x"
mountPath = "secret"
[secretStore.p]
kind = "pass"
[db.x]
family = "postgres"
hosts = ["h"]
password = "nope://a/b#c"
`, nil, "db.x.password: refers to a secret store that isn't defined; defined stores: p, v")

	probs = mustFail(t, `
[secretStore.v]
kind = "vault"
url = "http://x"
mountPath = "secret"
[db.x]
family = "postgres"
hosts = ["h"]
username = "v://db/x"
password = "bad name://`+marker+`"
`, nil, "db.x.username: invalid reference: a Vault reference needs a field", "db.x.password: invalid reference")
	for _, line := range FormatAll("/c.toml", probs) {
		if strings.Contains(line, marker) {
			t.Errorf("problem echoes the value: %s", line)
		}
	}
	mustFail(t, "[db.x]\nfamily = \"postgres\"\nhosts = [\"h\"]\nusername = 5", nil, "db.x.username: must be a string")
}

func TestVaultServers(t *testing.T) {
	two := func(a, b string) string {
		return `
[secretStore.a]
kind = "vault"
url = "` + a + `"
mountPath = "secret"
[secretStore.b]
kind = "vault"
url = "` + b + `"
mountPath = "kv"
`
	}
	// Different servers load, with one check-only warning listing them.
	cfg := mustLoad(t, two("http://one:8200", "http://two:8200"), nil)
	if len(cfg.Stores) != 2 || len(cfg.Warnings) != 1 {
		t.Fatalf("stores %v, warnings %v", cfg.Stores, cfg.Warnings)
	}
	w := cfg.Warnings[0]
	if !w.CheckOnly || w.Where != "secretStore.b" || !strings.Contains(w.Msg, "Vault stores use 2 servers (a: http://one:8200, b: http://two:8200)") || !strings.Contains(w.Msg, "Make sure it is valid on the server") {
		t.Errorf("warning = %+v", w)
	}
	// Three stores on two servers: still one warning.
	three := two("http://one:8200", "http://two:8200") + "[secretStore.c]\nkind = \"vault\"\nurl = \"http://ONE:8200/\"\nmountPath = \"x\"\n"
	if cfg := mustLoad(t, three, nil); len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0].Msg, "2 servers (a: http://one:8200, b: http://two:8200, c: http://ONE:8200/)") {
		t.Errorf("three stores: %v", cfg.Warnings)
	}
	// The same server spelled differently is one server.
	for _, pair := range [][2]string{
		{"http://vault:8200", "HTTP://VAULT:8200/"},
		{"https://vault", "https://vault:443"},
	} {
		if cfg := mustLoad(t, two(pair[0], pair[1]), nil); len(cfg.Warnings) != 0 {
			t.Errorf("%v: warnings %v", pair, cfg.Warnings)
		}
	}
	// url falls back to VAULT_ADDR.
	cfg = mustLoad(t, "[secretStore.a]\nkind = \"vault\"\nmountPath = \"secret\"", map[string]string{"VAULT_ADDR": "http://env:8200"})
	if cfg.Stores["a"].Location() != "http://env:8200" {
		t.Errorf("location = %q", cfg.Stores["a"].Location())
	}
}

func TestSeveralErrorsTogether(t *testing.T) {
	probs := mustFail(t, `
[log]
level = "loud"
[rex]
ratio = 2
[db.a]
family = "postgres"
[db.b]
family = "clickhouse"
hosts = ["x:1"]
password = "plain"
`, nil, "log.level", "rex.ratio", "db.a.hosts", "db.b.password")
	if len(probs) < 4 {
		t.Errorf("got %d problems", len(probs))
	}
}

func TestWarningsDontFail(t *testing.T) {
	cfg := mustLoad(t, `
[db.c]
family = "clickhouse"
hosts = ["a:9000", "b:9000"]
`, nil)
	if len(cfg.Warnings) != 1 || cfg.Warnings[0].Severity != problem.Warning {
		t.Errorf("warnings = %+v", cfg.Warnings)
	}
	// Errors come before warnings.
	probs := mustFail(t, "[db.c]\nfamily = \"clickhouse\"\nhosts = [\"a:9000\", \"b:9000\"]\n[log]\nlevel = \"x\"", nil)
	if probs[0].Severity != problem.Error || probs[len(probs)-1].Severity != problem.Warning {
		t.Errorf("order = %+v", probs)
	}
}

func TestSyntaxErrorHidesText(t *testing.T) {
	text := "[db.x]\nfamily = \"postgres\"\npassword = \"hunter2\nhosts = [\"h\"]\n"
	probs := mustFail(t, text, nil, "/c.toml: syntax error at line 3, column")
	for _, line := range FormatAll("/c.toml", probs) {
		if strings.Contains(line, "hunter2") {
			t.Errorf("syntax error echoes the text: %s", line)
		}
	}
	probs = mustFail(t, "db = 5\n", nil, "db: must be a table")
	if len(probs) != 1 {
		t.Errorf("structure error: %+v", probs)
	}
}

func TestLoadFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing.toml"), dc(nil))
	if exitcode.CodeOf(err) != exitcode.NoConfig {
		t.Errorf("missing file: %v", err)
	}
	p := filepath.Join(t.TempDir(), "c.toml")
	if err := os.WriteFile(p, []byte("[db.x]\nfamily = \"postgres\"\nhosts = [\"h\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p, dc(nil))
	if err != nil || cfg.Path != p {
		t.Errorf("Load = %+v, %v", cfg, err)
	}
}

func TestSuggest(t *testing.T) {
	valid := []string{"mountPath", "url", "kvVersion"}
	cases := map[string]string{"mountpath": "mountPath", "ulr": "url", "kvversion": "kvVersion", "zzzz": ""}
	for in, want := range cases {
		if got := suggest(in, valid); got != want {
			t.Errorf("suggest(%q) = %q, want %q", in, got, want)
		}
	}
	if levenshtein("", "abc") != 3 || levenshtein("kitten", "sitting") != 3 {
		t.Error("levenshtein")
	}
}
