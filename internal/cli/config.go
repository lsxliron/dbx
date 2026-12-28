package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/exitcode"
)

func noArgs(cmd *cobra.Command, args []string) error {
	if err := cobra.NoArgs(cmd, args); err != nil {
		return usageError(err)
	}
	return nil
}

func (a *app) configCmd() *cobra.Command {
	cfg := &cobra.Command{
		Use:   "config",
		Short: "Show, check or generate the config file",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return usageError(errors.New("missing subcommand: show, check or generate"))
		},
	}
	cfg.AddCommand(&cobra.Command{
		Use:   "show",
		Short: "Print the config file's path and contents, with passwords redacted",
		Long: `Print the config file's path and its contents. Every value under a key named
password is shown as [redacted] unless it is a reference. The contents are
re-encoded, so comments and key order are not kept. The file isn't validated;
use 'dbx config check' for that.`,
		Args: noArgs,
		RunE: a.runConfigShow,
	})
	cfg.AddCommand(&cobra.Command{
		Use:   "check",
		Short: "Validate the config file and list every problem",
		Args:  noArgs,
		RunE:  a.runConfigCheck,
	})
	cfg.AddCommand(&cobra.Command{
		Use:   "generate",
		Short: "Print a sample config file with every setting explained",
		Long: `Print a sample config to stdout: one PostgreSQL database on localhost:5432,
and every other setting commented out, with an example value and a comment
saying what it does. No config file is read. To start a config:

  dbx config generate > ~/.config/dbx/config.toml`,
		Args: noArgs,
		RunE: func(*cobra.Command, []string) error {
			_, err := a.log.Stdout().Write(config.Sample())
			return err
		},
	})
	return cfg
}

func (a *app) runConfigShow(*cobra.Command, []string) error {
	path, _, err := config.Locate(a.configFlag, a.d.Env, a.d.Home, a.d.Exists)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return exitcode.New(exitcode.NoConfig, "can't read "+path, err)
	}
	// The output is copied to the log file the config names, as for every
	// other command. Only a config that loads without errors is trusted for
	// that; otherwise the default log file is used, and the files are still
	// shown.
	if cfg, err := config.Load(path, backend.DecodeContext{Env: a.d.Env, Home: a.d.Home}); err == nil {
		a.log.Configure(cfg.Log.Level, cfg.Log.File, a.verbose)
	}
	out := a.log.Stdout()
	// The main file, then each imported file, each under a "# <path>"
	// line. An import that can't be followed is reported after the files.
	files, probs := config.Files(path, raw, a.d.Home)
	for i, f := range files {
		if i > 0 {
			fmt.Fprintln(out)
			if raw, err = os.ReadFile(f); err != nil {
				continue // reported in probs
			}
		}
		fmt.Fprintf(out, "# %s\n", f)
		redacted, line, col, err := config.Redact(raw)
		if err != nil {
			fmt.Fprintf(out, "dbx: %s: syntax error at line %d, column %d\n", f, line, col)
			continue
		}
		_, _ = out.Write(redacted)
	}
	for _, p := range probs {
		if p.Where != "" { // syntax errors are shown with their file above
			fmt.Fprintln(out, "dbx: "+p.String(path))
		}
	}
	return nil
}

func (a *app) runConfigCheck(*cobra.Command, []string) error {
	path, _, err := config.Locate(a.configFlag, a.d.Env, a.d.Home, a.d.Exists)
	if err != nil {
		return err
	}
	out := a.log.Stdout()
	cfg, err := config.Load(path, backend.DecodeContext{Env: a.d.Env, Home: a.d.Home})
	if err == nil {
		a.log.Configure(cfg.Log.Level, cfg.Log.File, a.verbose)
	}
	var probs *config.ProblemsError
	switch {
	case errors.As(err, &probs):
		for _, line := range config.FormatAll(path, probs.Problems) {
			fmt.Fprintln(out, "dbx: "+line)
		}
		return printedError{err}
	case err != nil:
		return err
	case len(cfg.Warnings) > 0:
		for _, line := range config.FormatAll(path, cfg.Warnings) {
			fmt.Fprintln(out, "dbx: "+line)
		}
	default:
		fmt.Fprintf(out, "dbx: %s: OK\n", path)
	}
	return nil
}
