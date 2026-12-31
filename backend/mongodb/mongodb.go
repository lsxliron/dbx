// Package mongodb is the MongoDB family: it runs mongosh.
//
// mongosh reads no password from its environment, and every way of passing
// one on its command line shows it in ps. So dbx starts mongosh without a
// connection (--nodb) and with a fixed startup script (--eval) that reads
// the URL, username and password from DBX_MONGO_* variables, connects,
// removes the variables, loads ~/.mongoshrc.js, and leaves the interactive
// shell (--shell) on that connection. The script holds no values, so argv
// never carries the URL's options or a credential.
package mongodb

import (
	"fmt"
	"net/netip"
	"net/url"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

// DefaultPort is the port mongosh uses when a mongodb:// host has none.
const DefaultPort = 27017

// The variables the startup script reads.
const (
	EnvURL      = "DBX_MONGO_URL"
	EnvUser     = "DBX_MONGO_USER"
	EnvPassword = "DBX_MONGO_PASSWORD"
)

// Script is the startup script, on one line so ps and --dry-run show it
// whole. It connects with the password as its own argument, so the password
// is never put in a URL and needs no escaping. It deletes the variables once
// connected, so programs the shell starts don't inherit the password, then
// loads ~/.mongoshrc.js, which mongosh skips when given --eval. An error in
// that file is printed and the shell still starts, as with plain mongosh.
const Script = `(() => { const e = process.env; ` +
	`db = e.DBX_MONGO_PASSWORD === undefined ? connect(e.DBX_MONGO_URL) : connect(e.DBX_MONGO_URL, e.DBX_MONGO_USER, e.DBX_MONGO_PASSWORD); ` +
	`delete e.DBX_MONGO_URL; delete e.DBX_MONGO_USER; delete e.DBX_MONGO_PASSWORD; ` +
	`const rc = require("path").join(require("os").homedir(), ".mongoshrc.js"); ` +
	`if (require("fs").existsSync(rc)) { try { load(rc); } catch (err) { console.error(rc + ": " + err); } } })()`

func init() { backend.Register(MongoDB{}) }

// MongoDB implements backend.Backend.
type MongoDB struct{}

// Entry is a decoded MongoDB entry.
type Entry struct {
	scheme   string // "mongodb" or "mongodb+srv"
	hosts    []backend.HostPort
	database string
	query    string // the URL's options, without the "?"
}

func (e *Entry) Hosts() []backend.HostPort { return e.hosts }
func (e *Entry) Database() string          { return e.database }
func (e *Entry) Params() map[string]any    { return map[string]any{} }

func (MongoDB) Name() string { return "mongodb" }

func (MongoDB) Keys() []string { return []string{"url", "database"} }

func (MongoDB) Candidates() []backend.Candidate { return []backend.Candidate{{Bin: "mongosh"}} }

// OwnedPrefixes removes inherited DBX_MONGO_* variables, so a stale one
// can't reach the script. mongosh's own MONGODB_* variables, such as
// MONGODB_PROXY, are kept: none of them holds credentials.
func (MongoDB) OwnedPrefixes() []string { return []string{"DBX_MONGO_"} }

func (MongoDB) Decode(alias string, raw toml.Primitive, md toml.MetaData, _ backend.DecodeContext) (backend.Entry, []problem.Problem) {
	where := "db." + alias
	m, err := backend.Table(md, raw)
	if err != nil {
		return nil, []problem.Problem{problem.Errorf(where, "must be a table")}
	}
	var probs []problem.Problem
	e := &Entry{}

	u, p := backend.DecodeString(where+".url", m, "url")
	probs = append(probs, p...)
	if _, ok := m["url"]; !ok {
		probs = append(probs, problem.Errorf(where+".url", `is required: the connection string, such as "mongodb://localhost:27017" or "mongodb+srv://cluster0.example.net"`))
	} else if len(p) == 0 {
		probs = append(probs, e.parseURL(where+".url", u)...)
	}

	database, p := backend.DecodeString(where+".database", m, "database")
	probs = append(probs, p...)
	if _, ok := m["database"]; ok && len(p) == 0 {
		switch {
		case database == "":
			probs = append(probs, problem.Errorf(where+".database", "must not be empty"))
		case e.database != "":
			probs = append(probs, problem.Errorf(where+".database", "is also in url (%q); set it in one place", e.database))
		default:
			e.database = database
		}
	}

	// mongosh can't ask for a password when dbx starts it, and connect()
	// takes a username only together with a password.
	_, hasUser := m["username"]
	_, hasPassword := m["password"]
	if hasUser != hasPassword {
		probs = append(probs, problem.Errorf(where, "a MongoDB entry needs both username and password, or neither: mongosh can't prompt for a password when dbx starts it"))
	}
	return e, probs
}

// parseURL reads a mongodb:// or mongodb+srv:// connection string without
// credentials: scheme://host[:port][,host[:port]...][/[database]][?options].
func (e *Entry) parseURL(where, s string) []problem.Problem {
	errorf := func(format string, args ...any) []problem.Problem {
		return []problem.Problem{problem.Errorf(where, format, args...)}
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || (scheme != "mongodb" && scheme != "mongodb+srv") {
		return errorf(`must start with "mongodb://" or "mongodb+srv://"`)
	}
	e.scheme = scheme
	// Any "@" is taken as credentials, wherever it is: a password holding
	// "/" or "?" would otherwise move it past the hosts. An "@" in an option
	// is written %40. No message below quotes the URL, which could then
	// hold part of a password.
	if strings.Contains(rest, "@") {
		return errorf("must not contain a username or password: set username, and password as a reference to a secret store (write an '@' in an option as %%40)")
	}
	end := strings.IndexAny(rest, "/?")
	if end < 0 {
		end = len(rest)
	}
	authority, tail := rest[:end], rest[end:]
	if authority == "" {
		return errorf("has no host")
	}
	hosts := strings.Split(authority, ",")
	for i, h := range hosts {
		which := "the host"
		if len(hosts) > 1 {
			which = fmt.Sprintf("host %d of %d", i+1, len(hosts))
		}
		if !strings.HasPrefix(h, "[") && strings.Count(h, ":") > 1 {
			return errorf("%s: an IPv6 address needs brackets, such as [::1]:27017", which)
		}
		hp, err := backend.ParseHostPort(h)
		if err != nil {
			return errorf("%s: %v", which, err)
		}
		e.hosts = append(e.hosts, hp)
	}
	if scheme == "mongodb+srv" {
		if len(e.hosts) != 1 || e.hosts[0].Port != 0 {
			return errorf("a mongodb+srv:// URL takes one host name and no port")
		}
		// mongosh looks up the _mongodb._tcp DNS record of the name, which
		// an IP address doesn't have.
		if _, err := netip.ParseAddr(e.hosts[0].Host); err == nil {
			return errorf("a mongodb+srv:// URL needs a DNS host name, not an IP address; use mongodb:// for an address")
		}
	}

	path, query, _ := strings.Cut(tail, "?")
	if path != "" {
		db, err := url.PathUnescape(strings.TrimPrefix(path, "/"))
		if err != nil || strings.Contains(db, "/") {
			return errorf("the database after the host must be one name")
		}
		e.database = db
	}
	if query != "" {
		opts, err := url.ParseQuery(query)
		if err != nil {
			return errorf("has invalid options after '?'")
		}
		for _, k := range sortedOptionNames(opts) {
			if k == "" {
				return errorf("has an option with no name after '?'")
			}
			for _, v := range opts[k] {
				if backend.SecretURLOption(k, v) {
					return errorf("option %q holds a secret, and the config holds no secrets", k)
				}
			}
		}
		e.query = query
	}
	return nil
}

func sortedOptionNames(opts url.Values) []string {
	names := make([]string, 0, len(opts))
	for k := range opts {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// URL is the connection string the script connects with. It never holds a
// username or password.
func (e *Entry) URL() string {
	hosts := make([]string, len(e.hosts))
	for i, h := range e.hosts {
		hosts[i] = h.String()
	}
	s := e.scheme + "://" + strings.Join(hosts, ",") + "/"
	if e.database != "" {
		s += url.PathEscape(e.database)
	}
	if e.query != "" {
		s += "?" + e.query
	}
	return s
}

func (MongoDB) Command(be backend.Entry, creds backend.Creds, passthrough []string) backend.Command {
	e := be.(*Entry)
	args := append([]string{"--nodb", "--norc", "--shell", "--eval", Script}, passthrough...)
	cmd := backend.Command{Args: args, Env: map[string]secret.Value{EnvURL: secret.New(e.URL())}}
	if creds.User != nil {
		cmd.Env[EnvUser] = *creds.User
	}
	if creds.Password != nil {
		cmd.Env[EnvPassword] = *creds.Password
	}
	return cmd
}
