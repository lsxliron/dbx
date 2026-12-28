package launch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	_ "github.com/lsxliron/dbx/backend/all"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/logging"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
	"github.com/lsxliron/dbx/store"
)

const (
	userMarker = "alice-USER-MARKER"
	passMarker = "hunter2-PASS-MARKER"
)

// fakeKind is a store kind whose instances return fixed values.
type fakeKind struct{}

type fakeInstance struct {
	name  string
	err   error
	calls *int
}

type fakeRef struct{ store, path, field string }

func (r fakeRef) Key() store.RefKey {
	return store.RefKey{Store: r.store, Path: r.path, Field: r.field}
}
func (r fakeRef) String() string { return r.store + "://" + r.path + "#" + r.field }

var instances = map[string]*fakeInstance{}

func (fakeKind) Kind() string   { return "fake" }
func (fakeKind) Keys() []string { return nil }
func (fakeKind) Decode(name string, _ toml.Primitive, _ toml.MetaData, _ backend.DecodeContext) (store.Instance, []problem.Problem) {
	in := &fakeInstance{name: name, calls: new(int)}
	instances[name] = in
	return in, nil
}

func (f *fakeInstance) Name() string     { return f.name }
func (f *fakeInstance) Kind() string     { return "fake" }
func (f *fakeInstance) Location() string { return "memory" }
func (f *fakeInstance) ParseRef(rest string) (store.Ref, error) {
	path, field, _ := strings.Cut(rest, "#")
	return fakeRef{f.name, path, field}, nil
}
func (f *fakeInstance) Resolve(_ context.Context, refs []store.Ref) (map[store.RefKey]secret.Value, error) {
	*f.calls++
	if f.err != nil {
		return nil, f.err
	}
	out := map[store.RefKey]secret.Value{}
	for _, r := range refs {
		k := r.Key()
		switch k.Field {
		case "username":
			out[k] = secret.New(userMarker)
		case "password":
			out[k] = secret.New(passMarker)
		}
	}
	return out, nil
}

func init() { store.Register(fakeKind{}) }

const testConfig = `
[secretStore.fv]
kind = "fake"

[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
username = "fv://db/mydb1#username"
password = "fv://db/mydb1#password"
params = { sslmode = "disable" }
database = "myPgDatabase"

[db.analytics]
family = "clickhouse"
hosts = ["ch.internal:9000"]
username = "readonly"
password = "fv://work/analytics#password"

[db.localdev]
family = "postgres"
hosts = ["localhost:5432"]
username = "postgres"
`

func loadDB(t *testing.T, alias string) config.DB {
	t.Helper()
	cfg, err := config.Parse("/c.toml", []byte(testConfig), backend.DecodeContext{Env: func(string) (string, bool) { return "", false }, Home: "/h"})
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	return cfg.DBs[alias]
}

// ---- BuildEnv ----

func TestBuildEnv(t *testing.T) {
	inherited := []string{
		"PATH=/usr/bin", "HOME=/h", "PGPASSWORD=stale", "PGUSER=bob", "PGHOST=evil", "PGSSLROOTCERT=/x",
		"PGOPTIONS=-c x", "PSQLRC=/rc", "PSQL_HISTORY=/hist", "PAGER=less", "VAULT_TOKEN=tok", "VAULT_ADDR=http://v",
		"CLICKHOUSE_SECURE=1", "HOME=/dup",
	}
	set := map[string]secret.Value{"PGUSER": secret.New("alice"), "PGPASSWORD": secret.New("p")}
	got := BuildEnv(inherited, []string{"PG"}, set)
	want := []string{"PATH=/usr/bin", "HOME=/h", "PSQLRC=/rc", "PSQL_HISTORY=/hist", "PAGER=less", "CLICKHOUSE_SECURE=1", "PGPASSWORD=p", "PGUSER=alice"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuildEnv =\n%q\nwant\n%q", got, want)
	}

	ch := BuildEnv(inherited, []string{"CLICKHOUSE_"}, nil)
	if slices.Contains(ch, "CLICKHOUSE_SECURE=1") || !slices.Contains(ch, "PGPASSWORD=stale") {
		t.Errorf("clickhouse env = %q", ch)
	}

	none := BuildEnv(inherited, []string{"PG"}, map[string]secret.Value{"PGUSER": secret.New("postgres")})
	for _, kv := range none {
		if strings.HasPrefix(kv, "PGPASSWORD=") {
			t.Errorf("PGPASSWORD present without a password: %q", none)
		}
	}
	names := map[string]bool{}
	for _, kv := range got {
		n, _, _ := strings.Cut(kv, "=")
		if names[n] {
			t.Errorf("duplicate %s", n)
		}
		names[n] = true
	}
	if r := RemovedNames(inherited, []string{"PG"}); !reflect.DeepEqual(r, []string{"PGHOST", "PGOPTIONS", "PGPASSWORD", "PGSSLROOTCERT", "PGUSER", "VAULT_ADDR", "VAULT_TOKEN"}) {
		t.Errorf("RemovedNames = %q", r)
	}
}

// ---- Plan ----

func TestPlanPlaceholders(t *testing.T) {
	p := Plan(loadDB(t, "mydb1"), []string{"-c", "select 1"})
	if p.Command.Env["PGUSER"].Reveal() != "<fv://db/mydb1#username>" || p.Command.Env["PGPASSWORD"].Reveal() != "<fv://db/mydb1#password>" {
		t.Errorf("placeholders = %v / %v", p.Command.Env["PGUSER"].Reveal(), p.Command.Env["PGPASSWORD"].Reveal())
	}
	if len(p.Refs) != 2 || len(p.Candidates) != 1 {
		t.Errorf("plan = %+v", p)
	}
	a := Plan(loadDB(t, "analytics"), nil)
	if a.Command.Env["CLICKHOUSE_USER"].Reveal() != "readonly" || len(a.Refs) != 1 {
		t.Errorf("analytics plan env = %v", a.Command.Env)
	}
	if l := Plan(loadDB(t, "localdev"), nil); len(l.Refs) != 0 {
		t.Errorf("localdev refs = %v", l.Refs)
	}
}

// ---- Launch ----

type fakeExec struct {
	path      string
	argv, env []string
	err       error
	logClosed bool
	called    bool
}

func newLauncher(t *testing.T, found map[string]string, fx *fakeExec) (*Launcher, string, *bytes.Buffer) {
	t.Helper()
	state := t.TempDir()
	var out, errb bytes.Buffer
	log := logging.NewDefault(&out, &errb, func(k string) (string, bool) {
		if k == "XDG_STATE_HOME" {
			return state, true
		}
		return "", false
	}, "/h")
	logPath := filepath.Join(state, "dbx.log")
	l := &Launcher{
		LookPath: func(name string) (string, error) {
			if p, ok := found[name]; ok {
				if p == "dot" {
					return "./" + name, exec.ErrDot
				}
				return p, nil
			}
			return "", exec.ErrNotFound
		},
		Environ: func() []string {
			return []string{"PATH=/usr/bin:/bin", "PGPASSWORD=stale", "PGSSLMODE=require", "VAULT_TOKEN=tok", "TERM=xterm"}
		},
		Log: log,
	}
	l.Exec = func(path string, argv, env []string) error {
		fx.called = true
		fx.path, fx.argv, fx.env = path, argv, env
		// The log file must be closed: a line written now isn't copied.
		log.Info("probe-while-exec")
		b, _ := os.ReadFile(logPath)
		fx.logClosed = !strings.Contains(string(b), "probe-while-exec")
		return fx.err
	}
	return l, logPath, &errb
}

// TestExecLogNamesOnlyTheBinary checks the debug line before exec names the
// binary, not the arguments: the connection string and the passthrough
// arguments (which can hold anything the user typed) stay out of the log.
func TestExecLogNamesOnlyTheBinary(t *testing.T) {
	fx := &fakeExec{}
	l, logPath, _ := newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
	l.Log.Configure("debug", "", false)
	plan := Plan(loadDB(t, "mydb1"), []string{"-c", "select private_column"})
	if err := l.Launch(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(logPath)
	text := string(b)
	if !strings.Contains(text, "exec") || !strings.Contains(text, "argv0=psql") || !strings.Contains(text, "path=/usr/bin/psql") {
		t.Errorf("no exec line naming the binary:\n%s", text)
	}
	for _, leaked := range []string{"private_column", "dbname=", "host='", "MARKER"} {
		if strings.Contains(text, leaked) {
			t.Errorf("log has %q:\n%s", leaked, text)
		}
	}
}

func TestLaunchPostgres(t *testing.T) {
	fx := &fakeExec{}
	l, logPath, errb := newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
	plan := Plan(loadDB(t, "mydb1"), []string{"-c", "select 1"})
	if err := l.Launch(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	wantArgv := []string{"psql", "-d", "host='localhost,localhost' port='5432,5433' dbname='myPgDatabase' sslmode='disable'", "-c", "select 1"}
	if fx.path != "/usr/bin/psql" || !reflect.DeepEqual(fx.argv, wantArgv) {
		t.Errorf("exec %q %q", fx.path, fx.argv)
	}
	// The dry-run argv equals the exec argv.
	if !reflect.DeepEqual(Argv(plan.Candidates[0], plan.Command), fx.argv) {
		t.Errorf("dry-run argv %q != exec argv %q", Argv(plan.Candidates[0], plan.Command), fx.argv)
	}
	wantEnv := []string{"PATH=/usr/bin:/bin", "TERM=xterm", "PGPASSWORD=" + passMarker, "PGUSER=" + userMarker}
	if !reflect.DeepEqual(fx.env, wantEnv) {
		t.Errorf("env = %q", fx.env)
	}
	if !fx.logClosed {
		t.Error("log file open during Exec")
	}
	if !strings.Contains(errb.String(), "dbx: connecting to mydb1 (postgres, localhost:5432)...") {
		t.Errorf("stderr = %q", errb.String())
	}
	for _, a := range fx.argv {
		if strings.Contains(a, "MARKER") {
			t.Errorf("credential in argv: %q", fx.argv)
		}
	}
	logText, _ := os.ReadFile(logPath)
	if strings.Contains(string(logText), "MARKER") || !strings.Contains(string(logText), "connecting to mydb1") {
		t.Errorf("log file = %s", logText)
	}
	if *instances["fv"].calls != 1 {
		t.Errorf("store resolved %d times, want 1", *instances["fv"].calls)
	}
}

func TestLaunchClickHouseFallback(t *testing.T) {
	fx := &fakeExec{}
	l, _, _ := newLauncher(t, map[string]string{"clickhouse-client": "dot", "clickhouse": "/opt/bin/clickhouse"}, fx)
	if err := l.Launch(context.Background(), Plan(loadDB(t, "analytics"), nil)); err != nil {
		t.Fatal(err)
	}
	if fx.path != "/opt/bin/clickhouse" || !reflect.DeepEqual(fx.argv, []string{"clickhouse", "client", "--host", "ch.internal", "--port", "9000"}) {
		t.Errorf("exec %q %q", fx.path, fx.argv)
	}
	if !slices.Contains(fx.env, "CLICKHOUSE_USER=readonly") || !slices.Contains(fx.env, "CLICKHOUSE_PASSWORD="+passMarker) || !slices.Contains(fx.env, "PGSSLMODE=require") {
		t.Errorf("env = %q", fx.env)
	}
	if slices.Contains(fx.env, "VAULT_TOKEN=tok") {
		t.Error("VAULT_TOKEN reached the client")
	}
}

// TestLaunchClickHouseConfigWarning checks dbx warns, before exec, when
// clickhouse-client's own config would replace the credentials dbx passes.
// The client config is found through the client's environment and working
// folder.
func TestLaunchClickHouseConfigWarning(t *testing.T) {
	fx := &fakeExec{}
	l, logPath, errb := newLauncher(t, map[string]string{"clickhouse-client": "/usr/bin/clickhouse-client"}, fx)
	home := t.TempDir()
	conf := filepath.Join(home, ".clickhouse-client", "config.xml")
	if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte("<config><password>x</password></config>"), 0o600); err != nil {
		t.Fatal(err)
	}
	environ := l.Environ
	l.Environ = func() []string { return append(environ(), "HOME="+home) }
	l.Getwd = func() (string, error) { return t.TempDir(), nil }
	if err := l.Launch(context.Background(), Plan(loadDB(t, "analytics"), nil)); err != nil {
		t.Fatal(err)
	}
	want := "dbx: warning: " + conf + " sets password; clickhouse-client uses it instead of the password dbx provides"
	if !strings.Contains(errb.String(), want) || !fx.called {
		t.Errorf("stderr = %q, exec called %v", errb.String(), fx.called)
	}
	if b, _ := os.ReadFile(logPath); !strings.Contains(string(b), conf+" sets password") {
		t.Errorf("log file = %s", b)
	}
	// PostgreSQL has no such check.
	fx, errb2 := &fakeExec{}, (*bytes.Buffer)(nil)
	l, _, errb2 = newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
	l.Environ = func() []string { return append(environ(), "HOME="+home) }
	if err := l.Launch(context.Background(), Plan(loadDB(t, "mydb1"), nil)); err != nil || strings.Contains(errb2.String(), "warning") {
		t.Errorf("postgres: %v, stderr %q", err, errb2.String())
	}
}

func TestLaunchFailures(t *testing.T) {
	// Not found, including a match only in the current directory.
	for _, found := range []map[string]string{nil, {"psql": "dot"}} {
		fx := &fakeExec{}
		l, _, _ := newLauncher(t, found, fx)
		err := l.Launch(context.Background(), Plan(loadDB(t, "mydb1"), nil))
		if exitcode.CodeOf(err) != exitcode.NoBinary || !strings.Contains(err.Error(), "PATH=/usr/bin:/bin") || fx.called {
			t.Errorf("found %v: err %v, exec called %v", found, err, fx.called)
		}
	}

	// Exec failure: 71, and the log file is reopened.
	fx := &fakeExec{err: errors.New("permission denied")}
	l, logPath, _ := newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
	err := l.Launch(context.Background(), Plan(loadDB(t, "mydb1"), nil))
	if exitcode.CodeOf(err) != exitcode.ExecFailed {
		t.Fatalf("err = %v", err)
	}
	l.Log.Info("after-failure")
	b, _ := os.ReadFile(logPath)
	if !strings.Contains(string(b), "after-failure") {
		t.Error("log file not reopened after a failed exec")
	}

	// Store errors map to exit codes.
	for sentinel, code := range map[error]int{store.ErrAuth: exitcode.Auth, store.ErrNotFound: exitcode.NotFound, store.ErrUnavailable: exitcode.Unavailable, errors.New("x"): exitcode.Internal} {
		fx := &fakeExec{}
		l, _, _ := newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
		db := loadDB(t, "mydb1")
		instances["fv"].err = store.Errorf(sentinel, "fv: failed")
		if sentinel.Error() == "x" {
			instances["fv"].err = sentinel
		}
		err := l.Launch(context.Background(), Plan(db, nil))
		if exitcode.CodeOf(err) != code || fx.called {
			t.Errorf("%v: code %d, exec called %v", sentinel, exitcode.CodeOf(err), fx.called)
		}
	}
}

func TestLaunchNoStore(t *testing.T) {
	fx := &fakeExec{}
	l, _, _ := newLauncher(t, map[string]string{"psql": "/usr/bin/psql"}, fx)
	if err := l.Launch(context.Background(), Plan(loadDB(t, "localdev"), nil)); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(fx.env, "PGUSER=postgres") {
		t.Errorf("env = %q", fx.env)
	}
	for _, kv := range fx.env {
		if strings.HasPrefix(kv, "PGPASSWORD=") {
			t.Errorf("stale PGPASSWORD reached the client: %q", fx.env)
		}
	}
}
