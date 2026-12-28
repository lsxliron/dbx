// Package backend defines the database-family interface and its registry.
//
// Each family lives in its own package under backend/ and registers itself
// from init(). backend/all imports every family.
package backend

import (
	"fmt"
	"sort"
	"sync"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

// Backend is one database family, such as PostgreSQL.
type Backend interface {
	Name() string // "postgres", "clickhouse"
	// Keys lists the family-specific keys of a [db.<alias>] table, spelled
	// exactly. The core checks key spelling against these.
	Keys() []string
	// Decode reads the family-specific fields of one [db.<alias>] table.
	// Common fields (family, tags, username, password) are decoded by the core.
	Decode(alias string, raw toml.Primitive, md toml.MetaData, dc DecodeContext) (Entry, []problem.Problem)
	Candidates() []Candidate // binaries to look for, in order
	// OwnedPrefixes lists variable-name prefixes removed from the inherited
	// environment, for example ["PG"].
	OwnedPrefixes() []string
	// Command builds the client's arguments and environment. creds holds
	// resolved values (or dry-run placeholders); it is never logged.
	Command(e Entry, creds Creds, passthrough []string) Command
}

// Preflighter is a Backend that checks the client's own settings just before
// dbx runs it, and warns about any that would replace what dbx passes.
type Preflighter interface {
	// Preflight returns warnings. cmd is what dbx will run: only the names
	// in cmd.Env are read, never the values. env is the client's
	// environment, and dir its working directory.
	Preflight(e Entry, cmd Command, passthrough []string, env func(string) (string, bool), dir string) []string
}

// Entry is a decoded, family-specific database entry.
type Entry interface {
	Hosts() []HostPort      // for list, info, and the "connecting" line
	Database() string       // "" if omitted
	Params() map[string]any // as written in the config, for info
}

// HostPort is one host. Port 0 means the config didn't give one.
type HostPort struct {
	Host string
	Port int
}

// DecodeContext gives decoders the environment and home directory without
// package-level state.
type DecodeContext struct {
	Env  func(string) (string, bool)
	Home string
}

// Candidate is a binary to look for, with arguments that go before the rest.
type Candidate struct {
	Bin         string
	LeadingArgs []string // {"clickhouse", ["client"]}
}

// Creds holds resolved credentials. A nil field is not configured.
type Creds struct {
	User     *secret.Value
	Password *secret.Value
}

// Command is what to run. Args never hold secrets.
type Command struct {
	Args []string
	Env  map[string]secret.Value
}

var (
	mu       sync.Mutex
	registry = map[string]Backend{}
)

// Register adds a family. It panics on an empty or duplicate name.
func Register(b Backend) {
	mu.Lock()
	defer mu.Unlock()
	name := b.Name()
	if name == "" {
		panic("backend: Register with an empty name")
	}
	if _, dup := registry[name]; dup {
		panic(fmt.Sprintf("backend: %q registered twice", name))
	}
	registry[name] = b
}

// Lookup returns the family registered under name.
func Lookup(name string) (Backend, bool) {
	mu.Lock()
	defer mu.Unlock()
	b, ok := registry[name]
	return b, ok
}

// Names returns the registered family names, sorted.
func Names() []string {
	mu.Lock()
	defer mu.Unlock()
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
