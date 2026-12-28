package clickhouse

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/secret"
)

// preflightFixture is a home folder, an XDG folder and a working folder
// with no client config, for tests to add files to.
type preflightFixture struct {
	t                 *testing.T
	home, xdg, dir    string
	xdgSet            bool
	user, password    bool
	host, passthrough string
}

func newPreflight(t *testing.T) *preflightFixture {
	root := t.TempDir()
	f := &preflightFixture{t: t, home: filepath.Join(root, "home"), xdg: filepath.Join(root, "xdg"), dir: filepath.Join(root, "work"), user: true, password: true, host: "ch.internal"}
	for _, d := range []string{f.home, f.xdg, f.dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *preflightFixture) write(path, text string) string {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

func (f *preflightFixture) run() []string {
	f.t.Helper()
	e, _ := decode(f.t, `hosts = ["`+f.host+`:9000"]`)
	var creds backend.Creds
	if f.user {
		u := secret.New("USER-MARKER")
		creds.User = &u
	}
	if f.password {
		p := secret.New("PASS-MARKER")
		creds.Password = &p
	}
	var pass []string
	if f.passthrough != "" {
		pass = strings.Fields(f.passthrough)
	}
	cmd := ClickHouse{}.Command(e, creds, pass)
	env := map[string]string{"HOME": f.home}
	if f.xdgSet {
		env["XDG_CONFIG_HOME"] = f.xdg
	}
	ws := ClickHouse{}.Preflight(e, cmd, pass, func(k string) (string, bool) { v, ok := env[k]; return v, ok }, f.dir)
	for _, w := range ws {
		if strings.Contains(w, "MARKER") {
			f.t.Errorf("a credential in a warning: %q", w)
		}
	}
	return ws
}

// keysIn returns the "sets <key>" part of each warning, with the file's
// base name.
func keysIn(ws []string) []string {
	var out []string
	for _, w := range ws {
		file, rest, _ := strings.Cut(w, " sets ")
		key, _, _ := strings.Cut(rest, ";")
		out = append(out, filepath.Base(file)+":"+key)
	}
	return out
}

const xmlCreds = `<clickhouse>
  <user>other</user>
  <password>secret</password>
  <prompt>x</prompt>
</clickhouse>`

func TestPreflightTopLevel(t *testing.T) {
	f := newPreflight(t)
	path := f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), xmlCreds)
	ws := f.run()
	if got := keysIn(ws); !slices.Equal(got, []string{"config.xml:user", "config.xml:password"}) {
		t.Fatalf("warnings = %q", ws)
	}
	if !strings.HasPrefix(ws[1], path+" sets password; clickhouse-client uses it instead of the password dbx provides") {
		t.Errorf("message = %q", ws[1])
	}
	// Only what dbx provides is checked.
	f.user = false
	if got := keysIn(f.run()); !slices.Equal(got, []string{"config.xml:password"}) {
		t.Errorf("no username from dbx: %v", got)
	}
	f.user, f.password = true, false
	if got := keysIn(f.run()); !slices.Equal(got, []string{"config.xml:user"}) {
		t.Errorf("no password from dbx: %v", got)
	}
	f.user = false
	if ws := f.run(); ws != nil {
		t.Errorf("no credentials from dbx: %v", ws)
	}
}

func TestPreflightNoOverride(t *testing.T) {
	f := newPreflight(t)
	if ws := f.run(); ws != nil {
		t.Errorf("no config: %v", ws)
	}
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), "<config><prompt>x</prompt><history_file>~/h</history_file></config>")
	if ws := f.run(); ws != nil {
		t.Errorf("config without credentials: %v", ws)
	}
	// A nested <password> isn't the client's password.
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), "<config><openSSL><client><password>x</password></client></openSSL></config>")
	if ws := f.run(); ws != nil {
		t.Errorf("nested password: %v", ws)
	}
	// A file the client can't parse isn't guessed at.
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), "<config><password>")
	if ws := f.run(); ws != nil {
		t.Errorf("broken XML: %v", ws)
	}
}

func TestPreflightSSHKey(t *testing.T) {
	f := newPreflight(t)
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), "<config><ssh_key_file>~/.ssh/id</ssh_key_file></config>")
	if got := keysIn(f.run()); !slices.Equal(got, []string{"config.xml:ssh_key_file"}) {
		t.Errorf("warnings = %v", got)
	}
}

func TestPreflightConnectionCredentials(t *testing.T) {
	f := newPreflight(t)
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), `<config>
  <connections_credentials>
    <connection><name>other.host</name><password>a</password></connection>
    <connection><name>ch.internal</name><user>u</user><password>b</password></connection>
    <connection><name>named</name><password>c</password></connection>
  </connections_credentials>
</config>`)
	got := keysIn(f.run())
	if !slices.Equal(got, []string{"config.xml:connections_credentials.ch.internal.user", "config.xml:connections_credentials.ch.internal.password"}) {
		t.Errorf("warnings = %v", got)
	}
	// --connection picks the entry by name instead of the host.
	for _, p := range []string{"--connection named", "--connection=named"} {
		f.passthrough = p
		if got := keysIn(f.run()); !slices.Equal(got, []string{"config.xml:connections_credentials.named.password"}) {
			t.Errorf("%s: warnings = %v", p, got)
		}
	}
	f.passthrough, f.host = "", "nomatch"
	if ws := f.run(); ws != nil {
		t.Errorf("no matching connection: %v", ws)
	}
}

func TestPreflightYAML(t *testing.T) {
	f := newPreflight(t)
	f.xdgSet = true
	f.write(filepath.Join(f.xdg, "clickhouse", "config.yaml"), `
user: other
prompt: x
connections_credentials:
  connection:
    - name: ch.internal
      password: b
`)
	got := keysIn(f.run())
	if !slices.Equal(got, []string{"config.yaml:user", "config.yaml:connections_credentials.ch.internal.password"}) {
		t.Errorf("warnings = %v", got)
	}
}

// TestPreflightLookupOrder checks only the file clickhouse-client loads is
// read: the first of ./clickhouse-client, the XDG config, ~/.clickhouse-client
// and /etc, each as .xml, .yaml or .yml; or the --config-file.
func TestPreflightLookupOrder(t *testing.T) {
	f := newPreflight(t)
	f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), xmlCreds)
	// The default XDG folder, ~/.config/clickhouse, comes first.
	f.write(filepath.Join(f.home, ".config", "clickhouse", "config.yml"), "prompt: x\n")
	if ws := f.run(); ws != nil {
		t.Errorf("~/.config/clickhouse/config.yml should win: %v", ws)
	}
	// With XDG_CONFIG_HOME set, ~/.config isn't looked at.
	f.xdgSet = true
	if got := keysIn(f.run()); !slices.Equal(got, []string{"config.xml:user", "config.xml:password"}) {
		t.Errorf("XDG_CONFIG_HOME set: %v", got)
	}
	// .xml before .yaml in the same place.
	f.write(filepath.Join(f.xdg, "clickhouse", "config.yaml"), "password: p\n")
	f.write(filepath.Join(f.xdg, "clickhouse", "config.xml"), "<config/>")
	if ws := f.run(); ws != nil {
		t.Errorf("config.xml should win over config.yaml: %v", ws)
	}
	// ./clickhouse-client.* in the working folder comes first of all.
	f.write(filepath.Join(f.dir, "clickhouse-client.xml"), "<config><password>p</password></config>")
	if got := keysIn(f.run()); !slices.Equal(got, []string{"clickhouse-client.xml:password"}) {
		t.Errorf("working folder: %v", got)
	}
	// --config-file and -C, relative to the working folder.
	f.write(filepath.Join(f.dir, "custom.xml"), "<config><user>u</user></config>")
	for _, p := range []string{"--config-file custom.xml", "--config-file=custom.xml", "-C custom.xml", "-Ccustom.xml"} {
		f.passthrough = p
		if got := keysIn(f.run()); !slices.Equal(got, []string{"custom.xml:user"}) {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestPreflightMergedFiles(t *testing.T) {
	f := newPreflight(t)
	main := f.write(filepath.Join(f.home, ".clickhouse-client", "config.xml"), "<config/>")
	d := filepath.Dir(main)
	f.write(filepath.Join(d, "config.d", "b.yaml"), "password: p\n")
	f.write(filepath.Join(d, "conf.d", "a.conf"), "<config><user>u</user></config>")
	f.write(filepath.Join(d, "conf.d", ".hidden.xml"), "<config><password>p</password></config>")
	f.write(filepath.Join(d, "conf.d", "notes.txt"), "<config><password>p</password></config>")
	if got := keysIn(f.run()); !slices.Equal(got, []string{"a.conf:user", "b.yaml:password"}) {
		t.Errorf("warnings = %v", got)
	}
}
