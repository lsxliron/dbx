// Package launch turns a config entry into a running database client: it
// resolves the credentials, builds the client's arguments and environment,
// and replaces dbx with the client.
//
// This is the only package that calls secret.Value.Reveal.
package launch

import (
	"context"
	"errors"
	"sort"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/secret"
	"github.com/lsxliron/dbx/store"
)

// LaunchPlan is everything needed to connect, before any secret is read.
// Command holds placeholders, not secrets; --dry-run renders it.
type LaunchPlan struct {
	DB          config.DB
	Backend     backend.Backend
	Candidates  []backend.Candidate
	Refs        []store.Ref
	Passthrough []string
	Command     backend.Command
}

// Plan builds the plan for db. Command is built with placeholder credentials:
// a reference becomes "<ref text>", a plain username stays as written.
func Plan(db config.DB, passthrough []string) LaunchPlan {
	p := LaunchPlan{
		DB:          db,
		Backend:     db.Backend,
		Candidates:  db.Backend.Candidates(),
		Passthrough: passthrough,
	}
	for _, c := range []config.Credential{db.Username, db.Password} {
		if c.IsRef() {
			p.Refs = append(p.Refs, c.Ref)
		}
	}
	p.Command = db.Backend.Command(db.Entry, backend.Creds{
		User:     placeholder(db.Username),
		Password: placeholder(db.Password),
	}, passthrough)
	return p
}

func placeholder(c config.Credential) *secret.Value {
	switch {
	case !c.Set:
		return nil
	case c.IsRef():
		v := secret.New("<" + c.Ref.String() + ">")
		return &v
	default:
		v := secret.New(c.Plain)
		return &v
	}
}

// Resolve reads the plan's references, calling each store's Resolve once.
func Resolve(ctx context.Context, plan LaunchPlan) (backend.Creds, error) {
	db := plan.DB
	byStore := map[string][]store.Ref{}
	instances := map[string]store.Instance{}
	for _, c := range []config.Credential{db.Username, db.Password} {
		if c.IsRef() {
			name := c.Store.Name()
			byStore[name] = append(byStore[name], c.Ref)
			instances[name] = c.Store
		}
	}
	names := make([]string, 0, len(byStore))
	for n := range byStore {
		names = append(names, n)
	}
	sort.Strings(names)

	values := map[store.RefKey]secret.Value{}
	for _, name := range names {
		got, err := instances[name].Resolve(ctx, byStore[name])
		if err != nil {
			return backend.Creds{}, storeError(err)
		}
		for k, v := range got {
			values[k] = v
		}
	}

	pick := func(c config.Credential) (*secret.Value, error) {
		switch {
		case !c.Set:
			return nil, nil
		case !c.IsRef():
			v := secret.New(c.Plain)
			return &v, nil
		}
		v, ok := values[c.Ref.Key()]
		if !ok {
			return nil, exitcode.New(exitcode.Internal, "store "+c.Store.Name()+" returned no value for "+c.Ref.String(), nil)
		}
		return &v, nil
	}
	var creds backend.Creds
	var err error
	if creds.User, err = pick(db.Username); err != nil {
		return backend.Creds{}, err
	}
	if creds.Password, err = pick(db.Password); err != nil {
		return backend.Creds{}, err
	}
	return creds, nil
}

// storeError maps a store sentinel to an exit code.
func storeError(err error) error {
	switch {
	case errors.Is(err, store.ErrAuth):
		return exitcode.New(exitcode.Auth, "", err)
	case errors.Is(err, store.ErrNotFound):
		return exitcode.New(exitcode.NotFound, "", err)
	case errors.Is(err, store.ErrUnavailable):
		return exitcode.New(exitcode.Unavailable, "", err)
	case errors.Is(err, context.Canceled):
		return exitcode.New(exitcode.Cancelled, "cancelled", nil)
	default:
		return exitcode.New(exitcode.Internal, "", err)
	}
}

// Argv returns the client's argv for a candidate: its name, its leading
// arguments, then the command's arguments.
func Argv(c backend.Candidate, cmd backend.Command) []string {
	argv := append([]string{c.Bin}, c.LeadingArgs...)
	return append(argv, cmd.Args...)
}

// PlaceholderEnv returns the variables the plan would set, as sorted
// "NAME=value" lines, for --dry-run. Plan built Command with placeholders, so
// the values are reference text or plain usernames, never secrets.
func (p LaunchPlan) PlaceholderEnv() []string {
	names := make([]string, 0, len(p.Command.Env))
	for n := range p.Command.Env {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n + "=" + p.Command.Env[n].Reveal()
	}
	return out
}
