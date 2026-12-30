package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	_ "github.com/lsxliron/dbx/backend/all"
	"github.com/lsxliron/dbx/backend/mongodb"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/launch"
	"github.com/lsxliron/dbx/internal/picker"
	"github.com/lsxliron/dbx/internal/rex"
	"github.com/lsxliron/dbx/internal/version"
	_ "github.com/lsxliron/dbx/store/all"
)

const goodConfig = `
[secretStore.myVault]
kind = "vault"
url = "http://127.0.0.1:1"
mountPath = "secret"
kvVersion = 2

[db.mydb1]
family = "postgres"
hosts = ["localhost:5432"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"

[db.localdev]
family = "postgres"
hosts = ["localhost:5432"]
username = "postgres"

[rex]
openInNewBlock = true
`

type harness struct {
	t        *testing.T
	dir      string
	env      map[string]string
	stdin    *bytes.Buffer
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	tty      bool
	execArgv []string
	execEnv  []string
	execErr  error
	rexCalls int
	rexErr   error
	picked   string
	items    []picker.Item
	stores   []picker.Store
	version  string
}

func newHarness(t *testing.T, cfg string) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{t: t, dir: dir, stdin: &bytes.Buffer{}, env: map[string]string{
		"DBX_CONFIG_HOME": dir,
		"XDG_STATE_HOME":  filepath.Join(dir, "state"),
		"PATH":            "/usr/bin",
	}}
	if cfg != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *harness) run(args ...string) int {
	h.stdout.Reset()
	h.stderr.Reset()
	env := func(k string) (string, bool) { v, ok := h.env[k]; return v, ok }
	environ := func() []string {
		var out []string
		for k, v := range h.env {
			out = append(out, k+"="+v)
		}
		return out
	}
	return Run(args, Deps{
		Env:     env,
		Environ: environ,
		Stdin:   h.stdin,
		Stdout:  &h.stdout,
		Stderr:  &h.stderr,
		Home:    filepath.Join(h.dir, "home"),
		IsTTY:   func(any) bool { return h.tty },
		OpenTTY: func() (*os.File, error) { return os.Open(os.DevNull) },
		Pick: func(items []picker.Item, stores []picker.Store, version string, _ *os.File) (string, error) {
			h.items = items
			h.stores = stores
			h.version = version
			if h.picked == "" {
				return "", picker.ErrCancelled
			}
			return h.picked, nil
		},
		Exists: func(p string) bool { _, err := os.Stat(p); return err == nil },
		Launcher: launch.Launcher{
			LookPath: func(name string) (string, error) {
				if name == "psql" || name == "mongosh" {
					return "/usr/bin/" + name, nil
				}
				return "", exec.ErrNotFound
			},
			Exec: func(path string, argv, env []string) error {
				h.execArgv, h.execEnv = argv, env
				return h.execErr
			},
			Environ: environ,
		},
		Rex: rex.Opener{
			Env:    env,
			RexBin: func() (string, error) { return "/usr/bin/rex", nil },
			Run: func(context.Context, string, []string) error {
				h.rexCalls++
				return h.rexErr
			},
			Self:  func() (string, error) { return "/bin/dbx", nil },
			Getwd: func() (string, error) { return "/", nil },
		},
	})
}

func (h *harness) expect(code int, args ...string) {
	h.t.Helper()
	if got := h.run(args...); got != code {
		h.t.Fatalf("dbx %q = %d, want %d\nstdout:\n%s\nstderr:\n%s", args, got, code, h.stdout.String(), h.stderr.String())
	}
}

func TestUsageErrors(t *testing.T) {
	h := newHarness(t, goodConfig)
	for _, args := range [][]string{
		{"--bogus"},
		{"connect"},
		{"connect", "a", "b"},
		{"connect", "--nope", "mydb1"},
		{"bogus"},
		{"info", "mydb1", "--", "-x"},
		{"list", "extra"},
		{"config"},
		{},
	} {
		h.expect(exitcode.Usage, args...)
		if !strings.Contains(h.stderr.String(), "dbx: ") {
			t.Errorf("%q: stderr = %q", args, h.stderr.String())
		}
	}
	// Bare dbx without a terminal prints usage.
	h.expect(exitcode.Usage)
	if !strings.Contains(h.stderr.String(), "Usage:") {
		t.Errorf("bare dbx stderr = %q", h.stderr.String())
	}
}

func TestUnknownAlias(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.expect(exitcode.UnknownAlias, "connect", "mydb2")
	if !strings.Contains(h.stderr.String(), `dbx: unknown alias "mydb2"; did you mean "mydb1"?`) {
		t.Errorf("stderr = %q", h.stderr.String())
	}
	h.expect(exitcode.UnknownAlias, "info", "zzzzzz")
}

func TestConfigErrors(t *testing.T) {
	h := newHarness(t, `
[db.a]
family = "postgres"
hosts = ["h"]
password = "hunter2"
[db.b]
family = "mysql"
`)
	h.expect(exitcode.Config, "list")
	lines := strings.Split(strings.TrimSpace(h.stderr.String()), "\n")
	prefix := "dbx: " + filepath.Join(h.dir, "config.toml") + ": "
	if len(lines) != 2 || !strings.Contains(h.stderr.String(), prefix+"db.a.password:") || !strings.Contains(h.stderr.String(), prefix+"db.b.family:") {
		t.Errorf("stderr =\n%s", h.stderr.String())
	}
	if strings.Contains(h.stderr.String(), "hunter2") {
		t.Error("config error echoes the password")
	}

	h.expect(exitcode.Config, "config", "check")
	if !strings.Contains(h.stdout.String(), "db.b.family: unknown family") {
		t.Errorf("check stdout = %q", h.stdout.String())
	}

	// show doesn't validate: redacted contents.
	h.expect(0, "config", "show")
	if !strings.Contains(h.stdout.String(), `password = "[redacted]"`) || strings.Contains(h.stdout.String(), "hunter2") {
		t.Errorf("show stdout = %q", h.stdout.String())
	}

	h.env["DBX_CONFIG_HOME"] = filepath.Join(h.dir, "missing")
	h.expect(exitcode.NoConfig, "list")
}

func TestConfigShowBroken(t *testing.T) {
	h := newHarness(t, "[db.a]\npassword = \"hunter2\n")
	h.expect(0, "config", "show")
	out := h.stdout.String()
	if !strings.Contains(out, "syntax error at line 2, column") || strings.Contains(out, "hunter2") {
		t.Errorf("stdout = %q", out)
	}
}

func TestConfigCheck(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.expect(0, "config", "check")
	if !strings.HasSuffix(strings.TrimSpace(h.stdout.String()), ": OK") {
		t.Errorf("stdout = %q", h.stdout.String())
	}
	h = newHarness(t, "[db.c]\nfamily = \"clickhouse\"\nhosts = [\"a:9000\", \"b:9000\"]\n")
	h.expect(0, "config", "check")
	if !strings.Contains(h.stdout.String(), "warning: clickhouse uses only the first host") {
		t.Errorf("warnings-only stdout = %q", h.stdout.String())
	}
}

// TestConfigCheckUsesLogSettings checks config check copies its output to
// the [log] file the config names, like every other command, and to the
// default file when the config has errors.
func TestConfigCheckUsesLogSettings(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.log")
	h := newHarness(t, "[log]\nfile = \""+custom+"\"\n"+goodConfig)
	h.expect(0, "config", "check")
	if b, err := os.ReadFile(custom); err != nil || !strings.Contains(string(b), ": OK") {
		t.Errorf("custom log = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "state", "dbx.log")); err == nil {
		t.Error("output also went to the default log file")
	}
	// A config with errors can't be trusted for its log settings.
	h = newHarness(t, "[log]\nfile = \""+custom+"2\"\n[db.x]\nfamily = \"nope\"\n")
	h.expect(exitcode.Config, "config", "check")
	if _, err := os.Stat(custom + "2"); err == nil {
		t.Error("used the log file of a config with errors")
	}
	if b, err := os.ReadFile(filepath.Join(h.dir, "state", "dbx.log")); err != nil || !strings.Contains(string(b), "db.x.family") {
		t.Errorf("default log = %q, %v", b, err)
	}
}

// TestVaultServersWarnOnlyInCheck checks Vault stores on different servers
// are allowed: config check warns and exits 0, and other commands don't
// repeat the warning.
func TestVaultServersWarnOnlyInCheck(t *testing.T) {
	text := goodConfig + `
[secretStore.otherVault]
kind = "vault"
url = "http://127.0.0.2:1"
mountPath = "secret"
`
	h := newHarness(t, text)
	h.expect(0, "config", "check")
	if out := h.stdout.String(); !strings.Contains(out, "secretStore.otherVault: warning: Vault stores use 2 servers") {
		t.Errorf("config check = %q", out)
	}
	for _, args := range [][]string{{"list"}, {"connect", "localdev"}, {"connect", "--dry-run", "localdev"}} {
		h = newHarness(t, text)
		h.expect(0, args...)
		if strings.Contains(h.stderr.String()+h.stdout.String(), "servers") {
			t.Errorf("%v repeats the warning: %q", args, h.stderr.String())
		}
	}

	// With an error too, the config doesn't load: other commands print the
	// error but not the warning, and config check prints both.
	broken := text + "\n[db.bad]\nfamily = \"nosuch\"\n"
	h = newHarness(t, broken)
	h.expect(exitcode.Config, "list")
	if out := h.stderr.String(); !strings.Contains(out, "db.bad.family") || strings.Contains(out, "servers") {
		t.Errorf("list with an error = %q", out)
	}
	h = newHarness(t, broken)
	h.expect(exitcode.Config, "config", "check")
	if out := h.stdout.String() + h.stderr.String(); !strings.Contains(out, "db.bad.family") || !strings.Contains(out, "Vault stores use 2 servers") {
		t.Errorf("config check with an error = %q", out)
	}
}

// TestConfigShowUsesLogSettings is TestConfigCheckUsesLogSettings for
// config show, which also shows configs that don't load.
func TestConfigShowUsesLogSettings(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom.log")
	h := newHarness(t, "[log]\nfile = \""+custom+"\"\n"+goodConfig)
	h.expect(0, "config", "show")
	if b, err := os.ReadFile(custom); err != nil || !strings.Contains(string(b), "[log]") {
		t.Errorf("custom log = %q, %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "state", "dbx.log")); err == nil {
		t.Error("output also went to the default log file")
	}
	// A config with errors, or one that doesn't parse, uses the default.
	for _, text := range []string{
		"[log]\nfile = \"" + custom + "2\"\n[db.x]\nfamily = \"nope\"\n",
		"[log]\nfile = \"" + custom + "2\"\nbroken = [\n",
	} {
		h = newHarness(t, text)
		h.expect(0, "config", "show")
		if _, err := os.Stat(custom + "2"); err == nil {
			t.Errorf("%q: used the log file of a config that doesn't load", text)
		}
		if b, err := os.ReadFile(filepath.Join(h.dir, "state", "dbx.log")); err != nil || !strings.Contains(string(b), "# ") {
			t.Errorf("%q: default log = %q, %v", text, b, err)
		}
	}
}

func TestConnectPassthrough(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.expect(0, "connect", "localdev", "--", "-c", "select 1")
	if want := []string{"psql", "-d", "host='localhost' port='5432'", "-c", "select 1"}; !reflect.DeepEqual(h.execArgv, want) {
		t.Errorf("argv = %q", h.execArgv)
	}
	if h.rexCalls != 0 {
		t.Error("rex called without REX_SERVER")
	}
	if !strings.Contains(h.stderr.String(), "dbx: connecting to localdev (postgres, localhost:5432)...") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
	log, err := os.ReadFile(filepath.Join(h.dir, "state", "dbx.log"))
	if err != nil || !strings.Contains(string(log), "stderr dbx: connecting to localdev") {
		t.Errorf("log file = %q, %v", log, err)
	}
}

func TestRex(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.env["REX_SERVER"] = "sock"
	h.expect(0, "connect", "localdev")
	if h.rexCalls != 1 || h.execArgv != nil || !strings.Contains(h.stderr.String(), "dbx: opened localdev in a new Rex block") {
		t.Errorf("rex success: calls %d exec %q stderr %q", h.rexCalls, h.execArgv, h.stderr.String())
	}

	h.rexErr = errors.New("boom")
	h.expect(0, "connect", "localdev")
	if strings.Count(h.stderr.String(), "warning:") != 1 || h.execArgv == nil {
		t.Errorf("rex failure: stderr %q exec %q", h.stderr.String(), h.execArgv)
	}

	h.rexErr = rex.ErrTimeout
	h.expect(0, "connect", "localdev")
	if !strings.Contains(h.stderr.String(), "a Rex block may still open") {
		t.Errorf("timeout stderr = %q", h.stderr.String())
	}

	calls := h.rexCalls
	h.expect(0, "connect", "--here", "localdev")
	h.expect(0, "connect", "--dry-run", "localdev")
	if h.rexCalls != calls {
		t.Error("rex called with --here or --dry-run")
	}
}

func TestPauseOnError(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.stdin.WriteString("\nleft over")
	// The Vault store points at a closed port, but use an auth failure:
	// no VAULT_TOKEN and no helper token, with HOME pointing nowhere.
	h.env["HOME"] = h.dir
	t.Setenv("HOME", h.dir) // the Vault token helper reads the real HOME
	t.Setenv("VAULT_CONFIG_PATH", filepath.Join(h.dir, "none.hcl"))
	h.expect(exitcode.Auth, "connect", "--pause-on-error", "mydb1")
	if h.stdin.String() != "left over" {
		t.Errorf("stdin not read up to the newline: %q", h.stdin.String())
	}
	if strings.Count(h.stderr.String(), "no Vault token") != 1 || !strings.Contains(h.stderr.String(), "Press Enter") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
}

func TestExecFailure(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.execErr = errors.New("exec format error")
	h.expect(exitcode.ExecFailed, "connect", "localdev")
	if !strings.Contains(h.stderr.String(), "dbx: can't run /usr/bin/psql: exec format error") {
		t.Errorf("stderr = %q", h.stderr.String())
	}
}

func TestPicker(t *testing.T) {
	h := newHarness(t, "")
	h.tty = true
	if err := os.WriteFile(filepath.Join(h.dir, "config.toml"), []byte("# empty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.expect(0)
	if !strings.Contains(h.stderr.String(), "dbx: no connections configured in ") {
		t.Errorf("stderr = %q", h.stderr.String())
	}

	h = newHarness(t, goodConfig)
	h.tty = true
	h.expect(exitcode.Cancelled)
	if len(h.items) != 2 || !strings.HasPrefix(h.items[1].Config, "[db.mydb1]\nfamily = \"postgres\"\n") ||
		!strings.Contains(h.items[1].Config, `password = "myVault://db/mydb1#password"`) {
		t.Errorf("picker items = %+v", h.items)
	}
	wantStores := []picker.Store{{Name: "myVault", Kind: "vault",
		Config: "[secretStore.myVault]\nkind = \"vault\"\nurl = \"http://127.0.0.1:1\"\nmountPath = \"secret\"\nkvVersion = 2\n"}}
	if !reflect.DeepEqual(h.stores, wantStores) {
		t.Errorf("picker stores = %+v, want %+v", h.stores, wantStores)
	}
	if h.version != version.String() || h.version == "" {
		t.Errorf("picker version = %q, want %q", h.version, version.String())
	}
	h.picked = "localdev"
	h.expect(0)
	if len(h.execArgv) == 0 || h.execArgv[0] != "psql" {
		t.Errorf("picked connect argv = %q", h.execArgv)
	}
}

func TestListAndInfo(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.expect(0, "list", "--tag", "nope")
	if strings.TrimSpace(h.stdout.String()) != "ALIAS\tFAMILY\tHOSTS\tDATABASE\tTAGS" {
		t.Errorf("list = %q", h.stdout.String())
	}
	h.expect(0, "list", "--json")
	if !strings.Contains(h.stdout.String(), `"unstable": true`) || strings.Contains(h.stdout.String(), "myVault") {
		t.Errorf("json = %q", h.stdout.String())
	}
	h.expect(0, "info", "mydb1")
	if !strings.Contains(h.stdout.String(), "myVault://db/mydb1#password (store myVault, vault, http://127.0.0.1:1)") {
		t.Errorf("info = %q", h.stdout.String())
	}
	h.expect(0, "connect", "mydb1", "--dry-run")
	if !strings.Contains(h.stdout.String(), "PGPASSWORD=<myVault://db/mydb1#password>") || h.execArgv != nil {
		t.Errorf("dry-run = %q", h.stdout.String())
	}
}

// TestConnectMongoDB checks a MongoDB entry runs mongosh with the fixed
// startup script, and the URL and credentials go only in its environment.
func TestConnectMongoDB(t *testing.T) {
	text := goodConfig + `
[db.mongo]
family = "mongodb"
url = "mongodb://localhost:27017,localhost:27018/app?replicaSet=rs0"

[db.mongoAuth]
family = "mongodb"
url = "mongodb+srv://cluster0.example.net/?authSource=admin"
username = "myVault://db/mongo#username"
password = "myVault://db/mongo#password"
`
	h := newHarness(t, text)
	h.env["DBX_MONGO_PASSWORD"] = "stale"
	h.expect(0, "connect", "mongo", "--", "--quiet")
	if want := []string{"mongosh", "--nodb", "--norc", "--shell", "--eval", mongodb.Script, "--quiet"}; !reflect.DeepEqual(h.execArgv, want) {
		t.Errorf("argv = %q", h.execArgv)
	}
	var mongoEnv []string
	for _, kv := range h.execEnv {
		if strings.HasPrefix(kv, "DBX_MONGO_") {
			mongoEnv = append(mongoEnv, kv)
		}
	}
	if want := []string{"DBX_MONGO_URL=mongodb://localhost:27017,localhost:27018/app?replicaSet=rs0"}; !reflect.DeepEqual(mongoEnv, want) {
		t.Errorf("DBX_MONGO_* = %q, want %q", mongoEnv, want)
	}
	if !strings.Contains(h.stderr.String(), "dbx: connecting to mongo (mongodb, localhost:27017)...") {
		t.Errorf("stderr = %q", h.stderr.String())
	}

	h.expect(0, "connect", "--dry-run", "mongoAuth")
	out := h.stdout.String()
	for _, s := range []string{
		"DBX_MONGO_PASSWORD=<myVault://db/mongo#password>",
		"DBX_MONGO_USER=<myVault://db/mongo#username>",
		"DBX_MONGO_URL=mongodb+srv://cluster0.example.net/?authSource=admin",
		"DBX_MONGO_*",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("dry-run lacks %q:\n%s", s, out)
		}
	}
	h.expect(0, "info", "mongoAuth")
	if !strings.Contains(h.stdout.String(), "cluster0.example.net") {
		t.Errorf("info = %q", h.stdout.String())
	}
	h.expect(0, "config", "check")
}

func TestCompletion(t *testing.T) {
	h := newHarness(t, goodConfig)
	h.expect(0, "__complete", "connect", "")
	if !strings.Contains(h.stdout.String(), "localdev\nmydb1\n") {
		t.Errorf("completion = %q", h.stdout.String())
	}
	h = newHarness(t, "broken = [")
	h.expect(0, "__complete", "connect", "")
	if strings.Contains(h.stdout.String(), "mydb1") || strings.Contains(h.stderr.String(), "dbx:") {
		t.Errorf("completion with a broken config: %q / %q", h.stdout.String(), h.stderr.String())
	}
}

func TestPickerItem(t *testing.T) {
	h := newHarness(t, goodConfig)
	a := &app{d: Deps{Env: func(k string) (string, bool) { v, ok := h.env[k]; return v, ok }, Home: h.dir,
		Exists: func(p string) bool { _, err := os.Stat(p); return err == nil }}}
	cfg, err := a.loadQuiet()
	if err != nil {
		t.Fatal(err)
	}
	got := pickerItem(cfg.DBs["mydb1"])
	want := picker.Item{Alias: "mydb1", Family: "postgres", Hosts: []string{"localhost:5432"}, Stores: []string{"myVault"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pickerItem = %+v", got)
	}
	if got := pickerItem(cfg.DBs["localdev"]); got.Stores != nil {
		t.Errorf("plain credentials gave stores %v", got.Stores)
	}
}

func TestConfigGenerate(t *testing.T) {
	// No config file is needed, and none is read.
	h := newHarness(t, "")
	h.expect(0, "config", "generate")
	if got := h.stdout.String(); got != string(config.Sample()) || h.stderr.Len() != 0 {
		t.Errorf("stdout = %q, stderr = %q", got, h.stderr.String())
	}
	// A broken config doesn't stop it.
	h = newHarness(t, "this isn't [ TOML")
	h.expect(0, "config", "generate")
	if h.stdout.String() != string(config.Sample()) {
		t.Error("output differs with a broken config")
	}
	// The output, saved, is a config the other commands accept.
	if err := os.WriteFile(filepath.Join(h.dir, "config.toml"), h.stdout.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	h.expect(0, "config", "check")
	h.expect(0, "list")
	if !strings.Contains(h.stdout.String(), "local\tpostgres\tlocalhost:5432") {
		t.Errorf("list:\n%s", h.stdout.String())
	}
	h.expect(exitcode.Usage, "config", "generate", "extra")
}

func TestImportedFiles(t *testing.T) {
	h := newHarness(t, `
[imports]
paths = ["prod.toml"]

[secretStore.myVault]
kind = "vault"
url = "http://127.0.0.1:1"
mountPath = "secret"

[db.localdev]
family = "postgres"
hosts = ["localhost:5432"]
`)
	prod := filepath.Join(h.dir, "prod.toml")
	if err := os.WriteFile(prod, []byte(`# production databases
[db.proddb]
family = "postgres"
hosts = ["prod.internal:5432"]
username = "myVault://db/prod#username"
password = "myVault://db/prod#password"
tags = ["prod"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(h.dir, "config.toml")

	// list and info see the imported entry; info names its file.
	h.expect(0, "list")
	if !strings.Contains(h.stdout.String(), "proddb") || !strings.Contains(h.stdout.String(), "localdev") {
		t.Errorf("list:\n%s", h.stdout.String())
	}
	h.expect(0, "info", "proddb")
	if !strings.Contains(h.stdout.String(), "config\t"+prod) {
		t.Errorf("info proddb doesn't name its file:\n%s", h.stdout.String())
	}
	h.expect(0, "info", "localdev")
	if !strings.Contains(h.stdout.String(), "config\t"+main) {
		t.Errorf("info localdev doesn't name the main file:\n%s", h.stdout.String())
	}

	// config show prints both files, each under its path.
	h.expect(0, "config", "show")
	out := h.stdout.String()
	iMain, iProd := strings.Index(out, "# "+main+"\n"), strings.Index(out, "# "+prod+"\n")
	if iMain != 0 || iProd < 0 || !strings.Contains(out[iProd:], "proddb") || !strings.Contains(out[:iProd], "localdev") {
		t.Errorf("config show:\n%s", out)
	}

	// config check reports a problem in the imported file by its path.
	h.expect(0, "config", "check")
	if err := os.WriteFile(prod, []byte("[db.proddb]\nfamily = \"postgres\"\nhosts = [\"h:1\"]\npasword = \"x\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.expect(exitcode.Config, "config", "check")
	if !strings.Contains(h.stdout.String(), "dbx: "+prod+": db.proddb.pasword: unknown key") {
		t.Errorf("config check:\n%s", h.stdout.String())
	}
	// Other commands print it the same way.
	h.expect(exitcode.Config, "list")
	if !strings.Contains(h.stderr.String(), "dbx: "+prod+": db.proddb.pasword") {
		t.Errorf("list stderr:\n%s", h.stderr.String())
	}
}

func TestPickerConfigFromImportedFile(t *testing.T) {
	h := newHarness(t, "[imports]\npaths = [\"more.toml\"]\n[db.a]\nfamily = \"postgres\"\nhosts = [\"a:1\"]\n")
	if err := os.WriteFile(filepath.Join(h.dir, "more.toml"), []byte("[db.b]\nfamily = \"postgres\"\nhosts = [\"b:1\"]\ntags = [\"x\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.tty = true
	h.expect(exitcode.Cancelled)
	if len(h.items) != 2 {
		t.Fatalf("items = %+v", h.items)
	}
	if !strings.HasPrefix(h.items[0].Config, "[db.a]\n") || !strings.HasPrefix(h.items[1].Config, "[db.b]\n") || !strings.Contains(h.items[1].Config, `tags = ["x"]`) {
		t.Errorf("configs = %q, %q", h.items[0].Config, h.items[1].Config)
	}
}
