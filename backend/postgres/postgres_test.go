package postgres

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

func decode(t *testing.T, body string) (*Entry, []problem.Problem) {
	t.Helper()
	var raw struct{ DB map[string]toml.Primitive }
	md, err := toml.Decode("[db.x]\n"+body, &raw)
	if err != nil {
		t.Fatalf("toml: %v", err)
	}
	e, probs := Postgres{}.Decode("x", raw.DB["x"], md, backend.DecodeContext{})
	if e == nil {
		return nil, probs
	}
	return e.(*Entry), probs
}

func mustDecode(t *testing.T, body string) *Entry {
	t.Helper()
	e, probs := decode(t, body)
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %+v", probs)
	}
	return e
}

func TestWorkedExample(t *testing.T) {
	e := mustDecode(t, `
hosts = ["localhost:5432", "localhost:5433"]
params = { sslmode = "disable" }
database = "myPgDatabase"
`)
	got := Postgres{}.Command(e, backend.Creds{}, nil).Args
	want := []string{"-d", "host='localhost,localhost' port='5432,5433' dbname='myPgDatabase' sslmode='disable'"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("args = %q\nwant  %q", got, want)
	}
}

func TestConnInfo(t *testing.T) {
	tests := []struct{ body, want string }{
		{`hosts = ["db1"]`, "host='db1' port='5432'"},
		{`hosts = ["[::1]:6543"]`, "host='::1' port='6543'"},
		{`hosts = ["h"]
params = { connect_timeout = 5, application_name = "it's a \\ test" }`,
			`host='h' port='5432' application_name='it\'s a \\ test' connect_timeout='5'`},
		{`hosts = ["h"]
database = "x host=evil"`, "host='h' port='5432' dbname='x host=evil'"},
	}
	for _, tt := range tests {
		if got := ConnInfo(mustDecode(t, tt.body)); got != tt.want {
			t.Errorf("ConnInfo = %s\nwant       %s", got, tt.want)
		}
	}
}

func TestDecodeProblems(t *testing.T) {
	for _, k := range reserved {
		_, probs := decode(t, `hosts = ["h"]`+"\nparams = { "+k+` = "x" }`)
		if len(probs) != 1 || !strings.Contains(probs[0].Msg, "reserved") {
			t.Errorf("reserved key %q: problems = %+v", k, probs)
		}
	}
	bad := []string{
		``,                    // no hosts
		`hosts = []`,          // empty
		`hosts = "h"`,         // not a list
		`hosts = [1]`,         // not a string
		`hosts = ["h:99999"]`, // bad port
		`hosts = ["h"]` + "\ndatabase = 5",
		`hosts = ["h"]` + "\nparams = { sslmode = true }", // booleans not allowed
		`hosts = ["h"]` + "\nparams = { x = 1.5 }",
		`hosts = ["h"]` + "\nparams = 3",
	}
	for _, body := range bad {
		if _, probs := decode(t, body); len(probs) == 0 {
			t.Errorf("no problem for %q", body)
		}
	}
}

func TestCredentialsOnlyInEnv(t *testing.T) {
	e := mustDecode(t, `hosts = ["h"]`)
	u, p := secret.New("USER-MARKER"), secret.New("PASS-MARKER")
	cmd := Postgres{}.Command(e, backend.Creds{User: &u, Password: &p}, []string{"-c", "select 1"})
	for _, a := range cmd.Args {
		if strings.Contains(a, "MARKER") {
			t.Errorf("credential in args: %q", cmd.Args)
		}
	}
	if cmd.Env["PGUSER"].Reveal() != "USER-MARKER" || cmd.Env["PGPASSWORD"].Reveal() != "PASS-MARKER" {
		t.Error("credentials missing from env")
	}
	if got := cmd.Args[len(cmd.Args)-2:]; !reflect.DeepEqual(got, []string{"-c", "select 1"}) {
		t.Errorf("passthrough = %q", got)
	}
	noCreds := Postgres{}.Command(e, backend.Creds{}, nil)
	if len(noCreds.Env) != 0 {
		t.Errorf("env without creds = %v", noCreds.Env)
	}
}
