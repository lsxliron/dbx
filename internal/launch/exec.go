package launch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/logging"
)

// Launcher replaces dbx with the database client. Production uses
// exec.LookPath, syscall.Exec and os.Environ.
type Launcher struct {
	LookPath func(string) (string, error)
	Exec     func(path string, argv []string, env []string) error
	Environ  func() []string
	Getwd    func() (string, error) // nil means os.Getwd
	Log      *logging.Logger
}

// Launch finds the client, resolves the credentials, builds the environment,
// closes the log file and execs. It returns only on failure (or when Exec is
// a fake that returns nil).
func (l *Launcher) Launch(ctx context.Context, plan LaunchPlan) error {
	first := ""
	if hosts := plan.DB.Entry.Hosts(); len(hosts) > 0 {
		first = hosts[0].String()
	}
	l.Log.Infof("connecting to %s (%s, %s)...", plan.DB.Alias, plan.DB.Family, first)

	path, cand, err := l.find(plan.Candidates)
	if err != nil {
		return err
	}

	creds, err := Resolve(ctx, plan)
	if err != nil {
		return err
	}
	cmd := plan.Backend.Command(plan.DB.Entry, creds, plan.Passthrough)
	env := BuildEnv(l.Environ(), plan.Backend.OwnedPrefixes(), cmd.Env)
	argv := Argv(cand, cmd)
	if p, ok := plan.Backend.(backend.Preflighter); ok {
		for _, w := range p.Preflight(plan.DB.Entry, cmd, plan.Passthrough, envLookup(env), l.workDir()) {
			l.Log.Warn(w)
		}
	}
	l.Log.WithField("path", path).WithField("argv0", argv[0]).Debug("exec")

	l.Log.Close()
	if err := l.Exec(path, argv, env); err != nil {
		l.Log.Reopen()
		return exitcode.New(exitcode.ExecFailed, "can't run "+path, err)
	}
	return nil
}

// workDir is the directory the client will run in: dbx's own.
func (l *Launcher) workDir() string {
	getwd := l.Getwd
	if getwd == nil {
		getwd = os.Getwd
	}
	dir, _ := getwd()
	return dir
}

// envLookup looks a name up in an environment list; the last entry wins.
func envLookup(env []string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		for i := len(env) - 1; i >= 0; i-- {
			if k, v, ok := strings.Cut(env[i], "="); ok && k == name {
				return v, true
			}
		}
		return "", false
	}
}

// find returns the first candidate on PATH. A match in the current directory
// (exec.ErrDot) counts as not found.
func (l *Launcher) find(cands []backend.Candidate) (string, backend.Candidate, error) {
	var names []string
	for _, c := range cands {
		names = append(names, c.Bin)
		p, err := l.LookPath(c.Bin)
		if err == nil {
			return p, c, nil
		}
		if errors.Is(err, exec.ErrDot) {
			continue
		}
	}
	return "", backend.Candidate{}, exitcode.New(exitcode.NoBinary,
		fmt.Sprintf("can't find %s on PATH (PATH=%s)", strings.Join(names, " or "), l.pathVar()), nil)
}

func (l *Launcher) pathVar() string {
	for _, kv := range l.Environ() {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			return v
		}
	}
	return ""
}
