// Package all imports every secret-store kind for its registration side effect.
package all

import (
	_ "github.com/lsxliron/dbx/store/pass"
	_ "github.com/lsxliron/dbx/store/vault"
)
