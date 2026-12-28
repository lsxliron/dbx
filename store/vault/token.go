package vault

import (
	"strings"

	"github.com/hashicorp/vault/api/tokenhelper"

	"github.com/lsxliron/dbx/store"
)

// Token sources.
const (
	SourceEnv    = "env"    // VAULT_TOKEN
	SourceHelper = "helper" // a configured token_helper
	SourceFile   = "file"   // ~/.vault-token, through the built-in helper
)

// getToken finds the Vault token: VAULT_TOKEN, else the token helper (which
// falls back to ~/.vault-token). The first token found wins; a rejected token
// doesn't fall back to the next source.
//
// A token from the helper or the file belongs to whatever server the user
// logged in to. If VAULT_ADDR names a different server than storeAddr, the
// token is refused instead of being sent to the wrong server.
func getToken(env func(string) (string, bool), helper func() (tokenhelper.TokenHelper, error), storeAddr string) (token, source string, err error) {
	if v, ok := env("VAULT_TOKEN"); ok {
		if t := strings.TrimSpace(v); t != "" {
			return t, SourceEnv, nil
		}
	}
	h, err := helper()
	if err != nil {
		return "", "", store.Errorf(store.ErrAuth, "can't read the Vault token helper: %v", err)
	}
	t, err := h.Get()
	if err != nil {
		return "", "", store.Errorf(store.ErrAuth, "can't read the Vault token helper: %v", err)
	}
	t = strings.TrimSpace(t)
	if t == "" {
		return "", "", store.Errorf(store.ErrAuth, "no Vault token; run `vault login`")
	}
	source = SourceHelper
	if _, ok := h.(*tokenhelper.InternalTokenHelper); ok {
		source = SourceFile
	}
	if addr, ok := env("VAULT_ADDR"); ok && addr != "" {
		norm, err := NormalizeAddr(addr)
		if err != nil {
			return "", "", store.Errorf(store.ErrAuth, "invalid VAULT_ADDR; can't determine the saved Vault token's server")
		}
		if norm != storeAddr {
			return "", "", store.Errorf(store.ErrAuth,
				"token from %s belongs to VAULT_ADDR=%s, not %s", sourceName(source), addr, storeAddr)
		}
	}
	return t, source, nil
}

func sourceName(source string) string {
	if source == SourceFile {
		return "token file (~/.vault-token)"
	}
	return "token helper"
}
