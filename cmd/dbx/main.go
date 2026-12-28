// Command dbx connects to databases by alias, with credentials from a secret
// store.
package main

import (
	"os"

	_ "github.com/lsxliron/dbx/backend/all"
	"github.com/lsxliron/dbx/internal/cli"
	_ "github.com/lsxliron/dbx/store/all"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:]))
}
