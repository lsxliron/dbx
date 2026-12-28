// Package clickhouse is the ClickHouse family: it runs clickhouse-client.
package clickhouse

import (
	"strconv"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

func init() { backend.Register(ClickHouse{}) }

// ClickHouse implements backend.Backend.
type ClickHouse struct{}

// Entry is a decoded ClickHouse entry.
type Entry struct {
	hosts    []backend.HostPort
	database string
	params   map[string]any
}

func (e *Entry) Hosts() []backend.HostPort { return e.hosts }
func (e *Entry) Database() string          { return e.database }
func (e *Entry) Params() map[string]any    { return e.params }

var reserved = []string{"password", "user", "host", "port", "database", "config-file", "config", "ask-password", "connection"}

// normalize treats '-' and '_' as the same, and ignores case.
func normalize(k string) string { return strings.ToLower(strings.ReplaceAll(k, "_", "-")) }

func (ClickHouse) Name() string { return "clickhouse" }

func (ClickHouse) Keys() []string { return []string{"hosts", "database", "params"} }

func (ClickHouse) Candidates() []backend.Candidate {
	return []backend.Candidate{{Bin: "clickhouse-client"}, {Bin: "clickhouse", LeadingArgs: []string{"client"}}}
}

func (ClickHouse) OwnedPrefixes() []string { return []string{"CLICKHOUSE_"} }

func (ClickHouse) Decode(alias string, raw toml.Primitive, md toml.MetaData, _ backend.DecodeContext) (backend.Entry, []problem.Problem) {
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
	e.params, p = backend.DecodeParams(where+".params", m, backend.ParamRules{AllowBool: true, Reserved: reserved, Normalize: normalize})
	probs = append(probs, p...)

	if len(e.hosts) > 1 {
		probs = append(probs, problem.Warnf(where+".hosts", "clickhouse uses only the first host (%s); %d others ignored", e.hosts[0], len(e.hosts)-1))
	}
	for _, h := range e.hosts {
		if h.Port == 8123 || h.Port == 8443 {
			probs = append(probs, problem.Warnf(where+".hosts", "port %d is ClickHouse's HTTP port; clickhouse-client needs the native port (9000, or 9440 with TLS)", h.Port))
		}
	}
	return e, probs
}

func (ClickHouse) Command(be backend.Entry, creds backend.Creds, passthrough []string) backend.Command {
	e := be.(*Entry)
	first := e.hosts[0]
	args := []string{"--host", first.Host}
	if first.Port != 0 {
		args = append(args, "--port", strconv.Itoa(first.Port))
	}
	if e.database != "" {
		args = append(args, "--database", e.database)
	}
	for _, k := range backend.SortedParamKeys(e.params) {
		switch v := e.params[k].(type) {
		case string:
			args = append(args, "--"+k+"="+v)
		case int64:
			args = append(args, "--"+k+"="+strconv.FormatInt(v, 10))
		case bool:
			if v {
				args = append(args, "--"+k)
			}
		}
	}
	cmd := backend.Command{Args: append(args, passthrough...), Env: map[string]secret.Value{}}
	if creds.User != nil {
		cmd.Env["CLICKHOUSE_USER"] = *creds.User
	}
	if creds.Password != nil {
		cmd.Env["CLICKHOUSE_PASSWORD"] = *creds.Password
	}
	return cmd
}
