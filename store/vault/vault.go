// Package vault is the HashiCorp Vault KV store, through the Vault Go SDK.
package vault

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/hashicorp/vault/api"
	"github.com/hashicorp/vault/api/cliconfig"
	"github.com/hashicorp/vault/api/tokenhelper"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/ref"
	"github.com/lsxliron/dbx/internal/secret"
	"github.com/lsxliron/dbx/store"
)

// Timeout is the Vault client's per-request timeout.
const Timeout = 10 * time.Second

func init() { store.Register(Vault{}) }

// Vault implements store.Store.
type Vault struct{}

func (Vault) Kind() string   { return "vault" }
func (Vault) Keys() []string { return []string{"url", "mountPath", "kvVersion"} }

// Instance is one configured Vault store.
type Instance struct {
	name      string
	addr      string // as configured, used for requests
	normAddr  string // normalized, used for comparisons
	mount     string
	kvVersion int // 0: detect
	env       func(string) (string, bool)
	helper    func() (tokenhelper.TokenHelper, error)
}

func (Vault) Decode(name string, raw toml.Primitive, md toml.MetaData, dc backend.DecodeContext) (store.Instance, []problem.Problem) {
	where := "secretStore." + name
	m, err := backend.Table(md, raw)
	if err != nil {
		return nil, []problem.Problem{problem.Errorf(where, "must be a table")}
	}
	var probs []problem.Problem
	in := &Instance{name: name, env: dc.Env, helper: cliconfig.DefaultTokenHelper}

	urlStr, p := backend.DecodeString(where+".url", m, "url")
	probs = append(probs, p...)
	switch {
	case urlStr != "":
		in.addr = urlStr
		if in.normAddr, err = NormalizeAddr(urlStr); err != nil {
			probs = append(probs, problem.Errorf(where+".url", "%v", err))
		}
	case len(p) == 0:
		if v, ok := dc.Env("VAULT_ADDR"); ok && v != "" {
			in.addr = v
			if in.normAddr, err = NormalizeAddr(v); err != nil {
				probs = append(probs, problem.Errorf(where, "VAULT_ADDR: %v", err))
			}
		} else {
			probs = append(probs, problem.Errorf(where, "no Vault address: set url or VAULT_ADDR"))
		}
	}

	mount, p := backend.DecodeString(where+".mountPath", m, "mountPath")
	probs = append(probs, p...)
	if len(p) == 0 {
		switch _, ok := m["mountPath"]; {
		case !ok || mount == "":
			probs = append(probs, problem.Errorf(where+".mountPath", "is required, for example \"secret\""))
		case strings.HasPrefix(mount, "/") || strings.HasSuffix(mount, "/"):
			probs = append(probs, problem.Errorf(where+".mountPath", "may not start or end with '/'"))
		}
	}
	in.mount = mount

	if v, ok := m["kvVersion"]; ok {
		n, isInt := v.(int64)
		if !isInt || (n != 1 && n != 2) {
			probs = append(probs, problem.Errorf(where+".kvVersion", "must be 1 or 2"))
		} else {
			in.kvVersion = int(n)
		}
	}
	return in, probs
}

// NormalizeAddr parses a Vault address for comparison: scheme and host
// lowercased, the default port filled in, a trailing '/' removed. Hostnames
// aren't resolved.
func NormalizeAddr(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("must be an http:// or https:// URL with a host")
	}
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	return strings.ToLower(u.Scheme) + "://" + net.JoinHostPort(host, port) + strings.TrimRight(u.Path, "/"), nil
}

func (in *Instance) Name() string          { return in.name }
func (in *Instance) Kind() string          { return "vault" }
func (in *Instance) Location() string      { return in.addr }
func (in *Instance) SharedAddress() string { return in.normAddr }

type vaultRef struct{ store, path, field string }

func (r vaultRef) Key() store.RefKey {
	return store.RefKey{Store: r.store, Path: r.path, Field: r.field}
}
func (r vaultRef) String() string { return r.store + "://" + r.path + "#" + r.field }

func (in *Instance) ParseRef(rest string) (store.Ref, error) {
	path, field, hasField := ref.SplitField(rest)
	if !hasField {
		return nil, errors.New("a Vault reference needs a field: <store>://<path>#<field>")
	}
	if err := ref.CheckPath(path); err != nil {
		return nil, err
	}
	if err := ref.CheckField(field); err != nil {
		return nil, err
	}
	return vaultRef{store: in.name, path: path, field: field}, nil
}

// client builds the Vault client for the store's address. DefaultConfig
// reads VAULT_AGENT_ADDR, which NewClient would use instead of the address
// (for a unix:// agent, by routing connections to its socket). The agent
// address is cleared before NewClient, and SetAddress afterwards sets the
// store's address again, so neither VAULT_AGENT_ADDR nor VAULT_ADDR decides
// where the token goes.
func (in *Instance) client(token string) (*api.Client, error) {
	cfg := api.DefaultConfig()
	if cfg.Error != nil {
		return nil, store.Errorf(store.ErrUnavailable, "%s: Vault client configuration: %v", in.name, cfg.Error)
	}
	cfg.Timeout = Timeout
	cfg.MaxRetries = 0
	cfg.Address = in.addr
	cfg.AgentAddress = ""
	c, err := api.NewClient(cfg)
	if err != nil {
		return nil, store.Errorf(store.ErrUnavailable, "%s: Vault client: %v", in.name, err)
	}
	if err := c.SetAddress(in.addr); err != nil {
		return nil, store.Errorf(store.ErrUnavailable, "%s: Vault address: %v", in.name, err)
	}
	c.SetToken(token)
	return c, nil
}

func (in *Instance) Resolve(ctx context.Context, refs []store.Ref) (map[store.RefKey]secret.Value, error) {
	token, _, err := getToken(in.env, in.helper, in.normAddr)
	if err != nil {
		return nil, err
	}
	c, err := in.client(token)
	if err != nil {
		return nil, err
	}
	version := in.kvVersion
	if version == 0 {
		if version, err = detectVersion(ctx, c, in.name, in.mount); err != nil {
			return nil, err
		}
	}

	// One read per distinct path.
	byPath := map[string][]vaultRef{}
	var paths []string
	for _, r := range refs {
		vr := r.(vaultRef)
		if _, seen := byPath[vr.path]; !seen {
			paths = append(paths, vr.path)
		}
		byPath[vr.path] = append(byPath[vr.path], vr)
	}
	out := map[store.RefKey]secret.Value{}
	for _, path := range paths {
		data, err := read(ctx, c, in.name, version, in.mount, path)
		if err != nil {
			return nil, err
		}
		for _, r := range byPath[path] {
			v, ok := data[r.field]
			if !ok {
				return nil, store.Errorf(store.ErrNotFound, "%s: secret %s has no field %q", in.name, path, r.field)
			}
			s, ok := v.(string)
			if !ok {
				return nil, store.Errorf(store.ErrNotFound, "%s: field %q of secret %s isn't a string", in.name, r.field, path)
			}
			out[r.Key()] = secret.New(s)
		}
	}
	return out, nil
}
