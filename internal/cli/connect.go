package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/launch"
	"github.com/lsxliron/dbx/internal/ui"
)

// readLine reads up to and including the next newline, one byte at a time,
// so nothing after it is consumed.
func readLine(r io.Reader) {
	b := make([]byte, 1)
	for {
		n, err := r.Read(b)
		if err != nil || (n == 1 && b[0] == '\n') {
			return
		}
	}
}

type connectOpts struct {
	here, dryRun, pauseOnError bool
}

// oneAliasBeforeDash requires exactly one argument before "--". The
// arguments after "--" go to the client.
func oneAliasBeforeDash(cmd *cobra.Command, args []string) error {
	n := cmd.ArgsLenAtDash()
	if n < 0 {
		n = len(args)
	}
	switch {
	case n == 0:
		return usageError(errors.New("missing alias"))
	case n > 1:
		return usageError(fmt.Errorf("expected one alias, got %d arguments; put client arguments after --", n))
	}
	return nil
}

func splitArgs(cmd *cobra.Command, args []string) (alias string, passthrough []string) {
	n := cmd.ArgsLenAtDash()
	if n < 0 {
		n = len(args)
	}
	return args[0], args[n:]
}

func (a *app) connectCmd() *cobra.Command {
	var opts connectOpts
	cmd := &cobra.Command{
		Use:   "connect <alias> [-- <client args>]",
		Short: "Connect to a database",
		Long: `Connect to the database named <alias>. dbx resolves its credentials and
replaces itself with the client. Arguments after -- are passed to the client.

Inside Rex, with [rex] openInNewBlock = true, the connection opens in a new
Rex block; --here connects in the current terminal instead.`,
		Example: `  dbx connect mydb1
  dbx connect mydb1 -- -c 'select 1'
  dbx connect mydb1 --dry-run`,
		Args:              oneAliasBeforeDash,
		ValidArgsFunction: a.completeAliases,
		RunE: func(cmd *cobra.Command, args []string) error {
			alias, passthrough := splitArgs(cmd, args)
			err := a.connectAlias(cmd.Context(), alias, passthrough, opts)
			if err != nil && opts.pauseOnError {
				a.printError(err)
				fmt.Fprintln(a.log.Stderr(), "Press Enter to close.")
				readLine(a.d.Stdin)
				return printedError{err}
			}
			return err
		},
	}
	cmd.Flags().BoolVar(&opts.here, "here", false, "connect in this terminal, even inside Rex")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "show what would run, without reading secrets or running anything")
	cmd.Flags().BoolVar(&opts.pauseOnError, "pause-on-error", false, "wait for Enter after an error (used inside a new Rex block)")
	_ = cmd.Flags().MarkHidden("pause-on-error")
	return cmd
}

func (a *app) connectAlias(ctx context.Context, alias string, passthrough []string, opts connectOpts) error {
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	return a.connect(ctx, cfg, alias, passthrough, opts)
}

// connect is the shared connect flow, after the config is loaded.
func (a *app) connect(ctx context.Context, cfg *config.Config, alias string, passthrough []string, opts connectOpts) error {
	db, err := a.lookup(cfg, alias)
	if err != nil {
		return err
	}

	if a.d.Rex.Env != nil && a.d.Rex.ShouldOpen(cfg.Rex, opts.here, opts.dryRun) {
		err := a.d.Rex.Open(ctx, cfg.Rex, alias, cfg.Path, a.verbose, passthrough)
		if err == nil {
			a.log.Infof("opened %s in a new Rex block", alias)
			return nil
		}
		a.log.Warnf("can't open a new Rex block: %v; connecting here", err)
		a.log.WithField("error", fmt.Sprintf("%#v", err)).Debug("rex run failed")
	}

	plan := launch.Plan(db, passthrough)
	if opts.dryRun {
		removed := launch.RemovedNames(a.d.Environ(), plan.Backend.OwnedPrefixes())
		ui.RenderDryRun(a.log.Stdout(), a.isTTY(a.d.Stdout), plan, removed)
		return nil
	}
	return a.d.Launcher.Launch(ctx, plan)
}
