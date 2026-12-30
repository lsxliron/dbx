// Package store defines the secret-store interface and its registry.
//
// Each store kind lives in its own package under store/ and registers itself
// from init(). store/all imports every kind.
package store

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

// Store is one kind of secret store, such as Vault.
type Store interface {
	Kind() string   // "vault", "pass"
	Keys() []string // keys for this kind besides "kind", spelled exactly
	Decode(name string, raw toml.Primitive, md toml.MetaData, dc backend.DecodeContext) (Instance, []problem.Problem)
}

// Instance is one configured [secretStore.<name>].
type Instance interface {
	Name() string     // the section name, e.g. "myVault"
	Kind() string     // "vault", "pass"
	Location() string // Vault address or pass directory, for info
	// ParseRef parses the text after "<name>://". It is offline.
	ParseRef(rest string) (Ref, error)
	// Resolve reads every ref in one batch.
	Resolve(ctx context.Context, refs []Ref) (map[RefKey]secret.Value, error)
}

// ServerAddresser is implemented by instances that send one shared token to
// their server (Vault). ServerAddress is the normalized address, so the
// config check can warn when such stores use different servers.
type ServerAddresser interface {
	ServerAddress() string
}

// Ref is a parsed reference.
type Ref interface {
	Key() RefKey
	String() string // the reference text, safe to print
}

// RefKey identifies a secret uniquely across stores.
type RefKey struct {
	Store, Path, Field string
}

// Sentinel errors. Stores wrap one of these; the core maps them to exit codes.
var (
	ErrAuth        = errors.New("secret store authentication failed")
	ErrNotFound    = errors.New("secret not found")
	ErrUnavailable = errors.New("secret store unavailable")
)

// Error is a store error with a message for the user. errors.Is matches its
// sentinel.
type Error struct {
	Sentinel error
	Msg      string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Sentinel }

// Errorf builds an *Error.
func Errorf(sentinel error, format string, args ...any) error {
	return &Error{Sentinel: sentinel, Msg: fmt.Sprintf(format, args...)}
}

var (
	mu       sync.Mutex
	registry = map[string]Store{}
)

// Register adds a store kind. It panics on an empty or duplicate kind.
func Register(s Store) {
	mu.Lock()
	defer mu.Unlock()
	kind := s.Kind()
	if kind == "" {
		panic("store: Register with an empty kind")
	}
	if _, dup := registry[kind]; dup {
		panic(fmt.Sprintf("store: %q registered twice", kind))
	}
	registry[kind] = s
}

// Lookup returns the store kind registered under kind.
func Lookup(kind string) (Store, bool) {
	mu.Lock()
	defer mu.Unlock()
	s, ok := registry[kind]
	return s, ok
}

// Names returns the registered kinds, sorted.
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
