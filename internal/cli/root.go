// Package cli is dbx's command tree.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"slices"
	"sort"
	"syscall"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/config"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/launch"
	"github.com/lsxliron/dbx/internal/logging"
	"github.com/lsxliron/dbx/internal/picker"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/rex"
	"github.com/lsxliron/dbx/internal/version"
)

// Deps holds every outside dependency, so tests can replace them.
type Deps struct {
	Env     func(string) (string, bool)
	Environ func() []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
	Home    string
	// IsTTY reports whether a stream (Stdin or Stdout) is a terminal.
	IsTTY    func(stream any) bool
	OpenTTY  func() (*os.File, error)
	Pick     func(items []picker.Item, stores []picker.Store, version string, tty *os.File) (string, error)
	Exists   func(path string) bool
	Launcher launch.Launcher // Log is set by Run
	Rex      rex.Opener
}

// Execute runs dbx with the production dependencies.
func Execute(args []string) int {
	home, _ := os.UserHomeDir()
	return Run(args, Deps{
		Env:     os.LookupEnv,
		Environ: os.Environ,
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Home:    home,
		IsTTY: func(stream any) bool {
			f, ok := stream.(*os.File)
			return ok && term.IsTerminal(int(f.Fd()))
		},
		OpenTTY: func() (*os.File, error) { return os.OpenFile("/dev/tty", os.O_RDWR, 0) },
		Pick:    picker.Pick,
		Exists: func(p string) bool {
			fi, err := os.Stat(p)
			return err == nil && !fi.IsDir()
		},
		Launcher: launch.Launcher{
			LookPath: exec.LookPath,
			Exec:     syscall.Exec,
			Environ:  os.Environ,
		},
		Rex: rex.Opener{
			Env:    os.LookupEnv,
			RexBin: func() (string, error) { return exec.LookPath("rex") },
			Run:    rex.RunCommand,
			Self:   os.Executable,
			Getwd:  os.Getwd,
		},
	})
}

// app is the state shared by the commands of one run.
type app struct {
	d          Deps
	log        *logging.Logger
	configFlag string
	verbose    bool
}

// printedError marks an error that a command already printed.
type printedError struct{ err error }

func (e printedError) Error() string { return e.err.Error() }
func (e printedError) Unwrap() error { return e.err }

func usageError(err error) error {
	return exitcode.New(exitcode.Usage, "", err)
}

// Run executes dbx with args and returns the exit code.
func Run(args []string, d Deps) int {
	log := logging.NewDefault(d.Stdout, d.Stderr, d.Env, d.Home)
	d.Launcher.Log = log
	a := &app{d: d, log: log}
	root := a.rootCmd()
	root.SetArgs(args)
	root.SetIn(d.Stdin)
	root.SetOut(log.Stdout())
	root.SetErr(log.Stderr())

	err := root.ExecuteContext(context.Background())
	a.printError(err)
	log.Close()
	return exitcode.CodeOf(err)
}

func (a *app) printError(err error) {
	if err == nil {
		return
	}
	var pe printedError
	if errors.As(err, &pe) {
		return
	}
	w := a.log.Stderr()
	var probs *config.ProblemsError
	if errors.As(err, &probs) {
		// Check-only warnings are for config check, which prints its own
		// problems and never gets here.
		var shown []problem.Problem
		for _, p := range probs.Problems {
			if !p.CheckOnly {
				shown = append(shown, p)
			}
		}
		for _, line := range config.FormatAll(probs.Path, shown) {
			fmt.Fprintln(w, "dbx: "+line)
		}
		return
	}
	fmt.Fprintln(w, "dbx: "+err.Error())
	if exitcode.CodeOf(err) == exitcode.Usage {
		fmt.Fprintln(w, "Run 'dbx --help' for usage.")
	}
}

func (a *app) rootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "dbx",
		Short: "Connect to databases by alias, with credentials from a secret store",
		Long: `dbx connects to a database by its alias. It reads the entry from its config
file, fetches the username and password from Vault or pass, and replaces
itself with the database client (psql, clickhouse-client or mongosh),
passing the credentials in the client's environment, never on the command
line.

Run dbx with no arguments to pick a connection interactively.`,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return usageError(err)
			}
			return nil
		},
		RunE: a.runPicker,
		CompletionOptions: cobra.CompletionOptions{
			HiddenDefaultCmd: true,
		},
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error { return usageError(err) })
	root.PersistentFlags().StringVar(&a.configFlag, "config", "", "config file (default: see 'dbx config show')")
	root.PersistentFlags().BoolVar(&a.verbose, "verbose", false, "print debug messages")
	root.AddCommand(a.connectCmd(), a.listCmd(), a.infoCmd(), a.configCmd())
	return root
}

// loadConfig finds and loads the config, then applies its [log] table and
// prints its warnings.
func (a *app) loadConfig() (*config.Config, error) {
	cfg, err := a.loadQuiet()
	if err != nil {
		return nil, err
	}
	a.log.Configure(cfg.Log.Level, cfg.Log.File, a.verbose)
	for _, w := range cfg.Warnings {
		if w.CheckOnly {
			continue // config check reports it
		}
		file := cfg.Path
		if w.File != "" {
			file = w.File
		}
		if w.Where == "" {
			a.log.Warn(fmt.Sprintf("%s: %s", file, w.Msg))
		} else {
			a.log.Warn(fmt.Sprintf("%s: %s: %s", file, w.Where, w.Msg))
		}
	}
	return cfg, nil
}

func (a *app) loadQuiet() (*config.Config, error) {
	path, _, err := config.Locate(a.configFlag, a.d.Env, a.d.Home, a.d.Exists)
	if err != nil {
		return nil, err
	}
	return config.Load(path, backend.DecodeContext{Env: a.d.Env, Home: a.d.Home})
}

func (a *app) isTTY(stream any) bool { return a.d.IsTTY != nil && a.d.IsTTY(stream) }

// completeAliases offers the config's aliases. A config that doesn't load
// gives no completions and no error.
func (a *app) completeAliases(_ *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
	if len(args) > 0 {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	cfg, err := a.loadQuiet()
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	return aliases(cfg), cobra.ShellCompDirectiveNoFileComp
}

func aliases(cfg *config.Config) []string {
	out := make([]string, 0, len(cfg.DBs))
	for alias := range cfg.DBs {
		out = append(out, alias)
	}
	sort.Strings(out)
	return out
}

func (a *app) lookup(cfg *config.Config, alias string) (config.DB, error) {
	db, ok := cfg.DBs[alias]
	if ok {
		return db, nil
	}
	msg := fmt.Sprintf("unknown alias %q", alias)
	if s := config.Suggest(alias, aliases(cfg)); s != "" {
		msg += fmt.Sprintf("; did you mean %q?", s)
	} else {
		msg += "; run 'dbx list' to see the aliases"
	}
	return config.DB{}, exitcode.New(exitcode.UnknownAlias, msg, nil)
}

// runPicker is bare `dbx`: pick a connection, then connect.
func (a *app) runPicker(cmd *cobra.Command, _ []string) error {
	if !a.isTTY(a.d.Stdin) || !a.isTTY(a.d.Stdout) {
		fmt.Fprint(a.log.Stderr(), cmd.UsageString())
		return usageError(errors.New("the picker needs a terminal; use 'dbx connect <alias>'"))
	}
	cfg, err := a.loadConfig()
	if err != nil {
		return err
	}
	if len(cfg.DBs) == 0 {
		fmt.Fprintf(a.log.Stderr(), "dbx: no connections configured in %s\n", cfg.Path)
		return nil
	}
	// The config view shows each entry and store from the file it is
	// defined in. Each file is read and decoded once. A file that can't be
	// read or decoded leaves its views empty.
	files := map[string]*config.Tables{}
	tables := func(path string) *config.Tables {
		t, ok := files[path]
		if !ok {
			if raw, err := os.ReadFile(path); err == nil {
				t, _ = config.ParseTables(raw)
			}
			files[path] = t
		}
		return t
	}
	var items []picker.Item
	for _, alias := range aliases(cfg) {
		db := cfg.DBs[alias]
		it := pickerItem(db)
		if t := tables(db.Source); t != nil {
			it.Config, _ = t.Entry(alias)
		}
		items = append(items, it)
	}
	var stores []picker.Store
	for _, name := range slices.Sorted(maps.Keys(cfg.Stores)) {
		st := picker.Store{Name: name, Kind: cfg.Stores[name].Kind()}
		if t := tables(cfg.StoreSources[name]); t != nil {
			st.Config, _ = t.Store(name)
		}
		stores = append(stores, st)
	}
	tty, err := a.d.OpenTTY()
	if err != nil {
		return exitcode.New(exitcode.Internal, "can't open the terminal", err)
	}
	alias, err := a.d.Pick(items, stores, version.String(), tty)
	_ = tty.Close()
	if errors.Is(err, picker.ErrCancelled) {
		return exitcode.New(exitcode.Cancelled, "cancelled", nil)
	}
	if err != nil {
		return exitcode.New(exitcode.Internal, "picker failed", err)
	}
	return a.connect(cmd.Context(), cfg, alias, nil, connectOpts{})
}

// pickerItem describes an entry for the picker, including the names of the
// secret stores its credentials come from.
func pickerItem(db config.DB) picker.Item {
	it := picker.Item{Alias: db.Alias, Family: db.Family, Database: db.Entry.Database(), Tags: db.Tags}
	for _, h := range db.Entry.Hosts() {
		it.Hosts = append(it.Hosts, h.String())
	}
	for _, c := range []config.Credential{db.Username, db.Password} {
		if c.IsRef() && !slices.Contains(it.Stores, c.Store.Name()) {
			it.Stores = append(it.Stores, c.Store.Name())
		}
	}
	return it
}
