package config

import (
	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/store"
)

// Config is a loaded, validated config file.
type Config struct {
	Path   string   // the main config file
	Files  []string // Path, then every imported file, in the order read
	Log    LogConfig
	Rex    RexConfig
	Stores map[string]store.Instance
	// StoreSources maps each store's name to the config file it is defined
	// in.
	StoreSources map[string]string
	DBs          map[string]DB
	Warnings     []problem.Problem
}

// LogConfig is the [log] table.
type LogConfig struct {
	Level string // debug, info, warn, error
	File  string // absolute; "" means the default location
}

// RexConfig is the [rex] table.
type RexConfig struct {
	OpenInNewBlock bool
	Placement      string // right, below, window
	Ratio          float64
	Focus          bool
	LabelWithAlias bool
}

// DB is one [db.<alias>] entry.
type DB struct {
	Alias    string
	Family   string
	Tags     []string
	Username Credential
	Password Credential
	Entry    backend.Entry
	Backend  backend.Backend
	Source   string // the config file the entry is defined in
}

// Credential is a username or password as configured. Plain is set for a
// plain username; Ref and Store are set for a reference.
type Credential struct {
	Set   bool
	Plain string
	Ref   store.Ref
	Store store.Instance
}

// IsRef reports whether the credential is a reference.
func (c Credential) IsRef() bool { return c.Ref != nil }

func defaults() *Config {
	return &Config{
		Log: LogConfig{Level: "info"},
		Rex: RexConfig{
			OpenInNewBlock: false,
			Placement:      "right",
			Ratio:          0.5,
			Focus:          true,
			LabelWithAlias: true,
		},
		Stores:       map[string]store.Instance{},
		StoreSources: map[string]string{},
		DBs:          map[string]DB{},
	}
}

// Core keys, spelled exactly.
var (
	topKeys    = []string{"imports", "log", "rex", "secretStore", "db"}
	importKeys = []string{"paths"}
	logKeys    = []string{"level", "file"}
	rexKeys    = []string{"openInNewBlock", "placement", "ratio", "focus", "labelWithAlias"}
	storeKeys  = []string{"kind"}
	dbKeys     = []string{"family", "tags", "username", "password"}
)

var (
	logLevels  = []string{"debug", "info", "warn", "error"}
	placements = []string{"right", "below", "window"}
)
