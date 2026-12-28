// Package postgres is the PostgreSQL family: it runs psql.
package postgres

import (
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

// DefaultPort is written into the connection string when the config gives none.
const DefaultPort = 5432

func init() { backend.Register(Postgres{}) }

// Postgres implements backend.Backend.
type Postgres struct{}

// Entry is a decoded PostgreSQL entry.
type Entry struct {
	hosts    []backend.HostPort
	database string
	params   map[string]any
}

func (e *Entry) Hosts() []backend.HostPort { return e.hosts }
func (e *Entry) Database() string          { return e.database }
func (e *Entry) Params() map[string]any    { return e.params }

var reserved = []string{"password", "passfile", "user", "host", "hostaddr", "port", "dbname", "service"}

func (Postgres) Name() string { return "postgres" }

func (Postgres) Keys() []string { return []string{"hosts", "database", "params"} }

func (Postgres) Candidates() []backend.Candidate { return []backend.Candidate{{Bin: "psql"}} }

func (Postgres) OwnedPrefixes() []string { return []string{"PG"} }

func (Postgres) Decode(alias string, raw toml.Primitive, md toml.MetaData, _ backend.DecodeContext) (backend.Entry, []problem.Problem) {
	where := "db." + alias
	m, err := backend.Table(md, raw)
	if err != nil {
		return nil, []problem.Problem{problem.Errorf(where, "must be a table")}
	}
	var probs []problem.Problem
	e := &Entry{}
	var p []problem.Problem
	e.hosts, p = backend.DecodeHosts(where+".hosts", m)
	probs = append(probs, p...)
	e.database, p = backend.DecodeString(where+".database", m, "database")
	probs = append(probs, p...)
	e.params, p = backend.DecodeParams(where+".params", m, backend.ParamRules{Reserved: reserved})
	probs = append(probs, p...)
	return e, probs
}

// quote writes a libpq connection-string value: single-quoted, with
// backslashes and single quotes escaped, so a value can never add a field.
func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// ConnInfo builds the connection string. It never holds a user or password.
func ConnInfo(e *Entry) string {
	hosts := make([]string, len(e.hosts))
	ports := make([]string, len(e.hosts))
	for i, h := range e.hosts {
		hosts[i] = h.Host
		port := h.Port
		if port == 0 {
			port = DefaultPort
		}
		ports[i] = strconv.Itoa(port)
	}
	parts := []string{
		"host=" + quote(strings.Join(hosts, ",")),
		"port=" + quote(strings.Join(ports, ",")),
	}
	if e.database != "" {
		parts = append(parts, "dbname="+quote(e.database))
	}
	for _, k := range backend.SortedParamKeys(e.params) {
		var v string
		switch val := e.params[k].(type) {
		case string:
			v = val
		case int64:
			v = strconv.FormatInt(val, 10)
		}
		parts = append(parts, k+"="+quote(v))
	}
	return strings.Join(parts, " ")
}

func (Postgres) Command(be backend.Entry, creds backend.Creds, passthrough []string) backend.Command {
	e := be.(*Entry)
	cmd := backend.Command{
		Args: append([]string{"-d", ConnInfo(e)}, passthrough...),
		Env:  map[string]secret.Value{},
	}
	if creds.User != nil {
		cmd.Env["PGUSER"] = *creds.User
	}
	if creds.Password != nil {
		cmd.Env["PGPASSWORD"] = *creds.Password
	}
	return cmd
}
