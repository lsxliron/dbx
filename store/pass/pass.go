// Package pass is the pass (passwordstore.org) store. It runs `pass show`.
package pass

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/ref"
	"github.com/lsxliron/dbx/internal/secret"
	"github.com/lsxliron/dbx/store"
)

func init() { store.Register(Pass{}) }

// Pass implements store.Store.
type Pass struct{}

func (Pass) Kind() string   { return "pass" }
func (Pass) Keys() []string { return []string{"storeDir"} }

// Instance is one configured pass store.
type Instance struct {
	name string
	dir  string
	// Seams; production values come from the os and os/exec packages.
	passBin func() (string, error)
	environ func() []string
	stdin   *os.File
	stderr  *os.File
}

// ExpandHome expands a leading "~" or "~/" with home.
func ExpandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func (Pass) Decode(name string, raw toml.Primitive, md toml.MetaData, dc backend.DecodeContext) (store.Instance, []problem.Problem) {
	where := "secretStore." + name
	m, err := backend.Table(md, raw)
	if err != nil {
		return nil, []problem.Problem{problem.Errorf(where, "must be a table")}
	}
	in := &Instance{
		name:    name,
		passBin: func() (string, error) { return exec.LookPath("pass") },
		environ: os.Environ,
		stdin:   os.Stdin,
		stderr:  os.Stderr,
	}
	dir, probs := backend.DecodeString(where+".storeDir", m, "storeDir")
	if len(probs) > 0 {
		return in, probs
	}
	switch {
	case dir != "":
		dir = ExpandHome(dir, dc.Home)
		if !filepath.IsAbs(dir) {
			return in, []problem.Problem{problem.Errorf(where+".storeDir", "must be an absolute path or start with ~/")}
		}
	default:
		if v, ok := dc.Env("PASSWORD_STORE_DIR"); ok && v != "" {
			dir = v
		} else {
			dir = filepath.Join(dc.Home, ".password-store")
		}
	}
	in.dir = filepath.Clean(dir)
	return in, nil
}

func (in *Instance) Name() string     { return in.name }
func (in *Instance) Kind() string     { return "pass" }
func (in *Instance) Location() string { return in.dir }

type passRef struct{ store, path string }

func (r passRef) Key() store.RefKey { return store.RefKey{Store: r.store, Path: r.path} }
func (r passRef) String() string    { return r.store + "://" + r.path }

func (in *Instance) ParseRef(rest string) (store.Ref, error) {
	if strings.Contains(rest, "#") {
		return nil, errors.New("a pass reference has no field: use <store>://<path>")
	}
	if err := ref.CheckPath(rest); err != nil {
		return nil, err
	}
	return passRef{store: in.name, path: rest}, nil
}

// withStoreDir returns env with PASSWORD_STORE_DIR set to dir, replacing any
// existing entry.
func withStoreDir(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PASSWORD_STORE_DIR=") {
			out = append(out, kv)
		}
	}
	return append(out, "PASSWORD_STORE_DIR="+dir)
}

func (in *Instance) Resolve(ctx context.Context, refs []store.Ref) (map[store.RefKey]secret.Value, error) {
	out := map[store.RefKey]secret.Value{}
	for _, r := range refs {
		key := r.Key()
		if _, done := out[key]; done {
			continue
		}
		v, err := in.show(ctx, key.Path)
		if err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, nil
}

func (in *Instance) show(ctx context.Context, path string) (secret.Value, error) {
	fi, err := os.Stat(filepath.Join(in.dir, path+".gpg"))
	if err != nil || !fi.Mode().IsRegular() {
		return secret.Value{}, store.Errorf(store.ErrNotFound, "%s: no pass entry %s in %s", in.name, path, in.dir)
	}
	bin, err := in.passBin()
	if err != nil {
		return secret.Value{}, store.Errorf(store.ErrUnavailable, "%s: pass isn't installed or isn't on PATH", in.name)
	}
	cmd := exec.CommandContext(ctx, bin, "show", "--", path)
	cmd.Env = withStoreDir(in.environ(), in.dir)
	cmd.Stdin = in.stdin   // gpg may ask for a passphrase
	cmd.Stderr = in.stderr // pass's own message shows the cause
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return secret.Value{}, store.Errorf(store.ErrAuth, "%s: `pass show %s` failed (exit %d)", in.name, path, exitErr.ExitCode())
		}
		return secret.Value{}, store.Errorf(store.ErrUnavailable, "%s: can't run pass: %v", in.name, err)
	}
	line, _, _ := strings.Cut(stdout.String(), "\n")
	line = strings.TrimSuffix(line, "\r")
	if line == "" {
		return secret.Value{}, store.Errorf(store.ErrNotFound, "%s: the first line of pass entry %s is empty", in.name, path)
	}
	return secret.New(line), nil
}
