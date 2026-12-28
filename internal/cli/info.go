package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/lsxliron/dbx/internal/ui"
)

func (a *app) infoCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "info <alias>",
		Short: "Show a connection's settings and where its credentials come from",
		Long: `Show a connection's settings: family, hosts, database, tags, params, and the
references for its username and password with their stores. No secret store
is contacted.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := oneAliasBeforeDash(cmd, args); err != nil {
				return err
			}
			if cmd.ArgsLenAtDash() >= 0 {
				return usageError(errors.New("info takes no client arguments"))
			}
			return nil
		},
		ValidArgsFunction: a.completeAliases,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			db, err := a.lookup(cfg, args[0])
			if err != nil {
				return err
			}
			ui.RenderInfo(a.log.Stdout(), a.isTTY(a.d.Stdout), db, db.Source)
			return nil
		},
	}
}
