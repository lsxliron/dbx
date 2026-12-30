// Package all imports every database family for its registration side effect.
package all

import (
	_ "github.com/lsxliron/dbx/backend/clickhouse"
	_ "github.com/lsxliron/dbx/backend/mongodb"
	_ "github.com/lsxliron/dbx/backend/postgres"
)
