package vault

import (
	"context"
	"errors"
	"net/http"

	"github.com/hashicorp/vault/api"

	"github.com/lsxliron/dbx/store"
)

// detectVersion asks Vault which KV version a mount uses. "2" means v2; a
// missing value or "1" means v1.
func detectVersion(ctx context.Context, c *api.Client, name, mount string) (int, error) {
	s, err := c.Logical().ReadWithContext(ctx, "sys/internal/ui/mounts/"+mount)
	if err != nil {
		var re *api.ResponseError
		if errors.As(err, &re) && re.StatusCode == http.StatusForbidden {
			return 0, store.Errorf(store.ErrAuth, "%s: can't detect KV version of %s; set kvVersion", name, mount)
		}
		return 0, unavailable(name, c, err)
	}
	var opts map[string]any
	if s != nil && s.Data != nil {
		opts, _ = s.Data["options"].(map[string]any)
	}
	version, _ := opts["version"].(string)
	switch version {
	case "2":
		return 2, nil
	case "", "1":
		return 1, nil
	default:
		return 0, store.Errorf(store.ErrUnavailable, "%s: mount %s reports an unexpected KV version %q", name, mount, version)
	}
}

// read fetches one secret's data.
func read(ctx context.Context, c *api.Client, name string, version int, mount, path string) (map[string]any, error) {
	var (
		kv  *api.KVSecret
		err error
	)
	if version == 2 {
		kv, err = c.KVv2(mount).Get(ctx, path)
	} else {
		kv, err = c.KVv1(mount).Get(ctx, path)
	}
	if err != nil {
		return nil, classify(ctx, c, name, err, path)
	}
	if kv == nil || kv.Data == nil {
		return nil, store.Errorf(store.ErrNotFound, "%s: secret %s not found (deleted?)", name, path)
	}
	return kv.Data, nil
}

// classify maps a read error to a store error.
func classify(ctx context.Context, c *api.Client, name string, err error, path string) error {
	if errors.Is(err, api.ErrSecretNotFound) {
		return store.Errorf(store.ErrNotFound, "%s: secret %s not found", name, path)
	}
	var re *api.ResponseError
	if !errors.As(err, &re) {
		return unavailable(name, c, err)
	}
	switch {
	case re.StatusCode == http.StatusForbidden:
		// Tell an expired token apart from a token without a policy.
		if _, lerr := c.Auth().Token().LookupSelfWithContext(ctx); lerr != nil {
			return store.Errorf(store.ErrAuth, "%s: token invalid or lacks lookup-self; run `vault login`", name)
		}
		return store.Errorf(store.ErrAuth, "%s: token has no access to %s", name, path)
	case re.StatusCode == http.StatusUnauthorized:
		return store.Errorf(store.ErrAuth, "%s: token rejected; run `vault login`", name)
	case re.StatusCode == http.StatusNotFound:
		return store.Errorf(store.ErrNotFound, "%s: secret %s not found", name, path)
	default:
		return store.Errorf(store.ErrUnavailable, "%s: Vault returned HTTP %d", name, re.StatusCode)
	}
}

func unavailable(name string, c *api.Client, err error) error {
	return store.Errorf(store.ErrUnavailable, "%s: can't reach Vault at %s: %v", name, c.Address(), err)
}
