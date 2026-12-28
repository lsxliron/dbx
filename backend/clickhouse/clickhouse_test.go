package clickhouse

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
	e, probs := ClickHouse{}.Decode("x", raw.DB["x"], md, backend.DecodeContext{})
	if e == nil {
		return nil, probs
	}
	return e.(*Entry), probs
}

func errorsOnly(probs []problem.Problem) []problem.Problem {
	var out []problem.Problem
	for _, p := range probs {
		if p.Severity == problem.Error {
			out = append(out, p)
		}
	}
	return out
}

func args(t *testing.T, body string) []string {
	t.Helper()
	e, probs := decode(t, body)
	if errs := errorsOnly(probs); len(errs) > 0 {
		t.Fatalf("problems: %+v", errs)
	}
	return ClickHouse{}.Command(e, backend.Creds{}, nil).Args
}

func TestCommand(t *testing.T) {
	tests := []struct {
		body string
		want []string
	}{
		{`hosts = ["ch.internal:9000"]`, []string{"--host", "ch.internal", "--port", "9000"}},
		{`hosts = ["ch.internal"]
params = { secure = true }`, []string{"--host", "ch.internal", "--secure"}}, // no --port: the client picks 9440
		{`hosts = ["a:9000", "b:9000"]`, []string{"--host", "a", "--port", "9000"}},
		{`hosts = ["[::1]:9000"]
database = "logs"
params = { max_threads = 4, format = "Pretty", multiline = false, verbose = true }`,
			[]string{"--host", "::1", "--port", "9000", "--database", "logs", "--format=Pretty", "--max_threads=4", "--verbose"}},
	}
	for _, tt := range tests {
		if got := args(t, tt.body); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("args = %q\nwant  %q", got, tt.want)
		}
	}
}

func TestWarnings(t *testing.T) {
	tests := []struct {
		body  string
		count int
		text  string
	}{
		{`hosts = ["a:9000", "b:9000", "c:9000"]`, 1, "only the first host (a:9000); 2 others ignored"},
		{`hosts = ["a:8123"]`, 1, "HTTP port"},
		{`hosts = ["a:8443"]`, 1, "HTTP port"},
		{`hosts = ["a:9000"]`, 0, ""},
	}
	for _, tt := range tests {
		_, probs := decode(t, tt.body)
		if len(probs) != tt.count {
			t.Errorf("%s: problems = %+v", tt.body, probs)
			continue
		}
		for _, p := range probs {
			if p.Severity != problem.Warning || !strings.Contains(p.Msg, tt.text) {
				t.Errorf("%s: problem = %+v", tt.body, p)
			}
		}
	}
}

func TestReserved(t *testing.T) {
	for _, k := range []string{"password", "user", "host", "port", "database", "config-file", "config_file", "config", "ask-password", "ask_password", "connection"} {
		_, probs := decode(t, `hosts = ["h"]`+"\nparams = { "+k+` = "x" }`)
		if len(errorsOnly(probs)) != 1 {
			t.Errorf("reserved %q: problems = %+v", k, probs)
		}
	}
	if _, probs := decode(t, `hosts = ["h"]`+"\nparams = { x = [1] }"); len(errorsOnly(probs)) != 1 {
		t.Errorf("array param accepted: %+v", probs)
	}
}

func TestCredentialsOnlyInEnv(t *testing.T) {
	e, _ := decode(t, `hosts = ["h:9000"]`)
	u, p := secret.New("USER-MARKER"), secret.New("PASS-MARKER")
	cmd := ClickHouse{}.Command(e, backend.Creds{User: &u, Password: &p}, nil)
	if strings.Contains(strings.Join(cmd.Args, " "), "MARKER") {
		t.Errorf("credential in args: %q", cmd.Args)
	}
	if cmd.Env["CLICKHOUSE_USER"].Reveal() != "USER-MARKER" || cmd.Env["CLICKHOUSE_PASSWORD"].Reveal() != "PASS-MARKER" {
		t.Error("credentials missing from env")
	}
}
