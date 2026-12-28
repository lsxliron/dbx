package cli

import (
	"github.com/spf13/cobra"

	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/ui"
)

func (a *app) listCmd() *cobra.Command {
	var tags []string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the configured connections",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return usageError(err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := a.loadConfig()
			if err != nil {
				return err
			}
			entries := ui.Entries(cfg, tags)
			if asJSON {
				if err := ui.RenderListJSON(a.log.Stdout(), cfg.Path, entries); err != nil {
					return exitcode.New(exitcode.Internal, "can't write JSON", err)
				}
				return nil
			}
			ui.RenderList(a.log.Stdout(), a.isTTY(a.d.Stdout), entries)
			return nil
		},
	}
	cmd.Flags().StringArrayVar(&tags, "tag", nil, "only entries with this tag (repeatable; any tag matches)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON (unstable: the output shape may change)")
	return cmd
}
