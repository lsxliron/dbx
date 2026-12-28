// Package rex opens a connection in a new Rex terminal block by running
// `rex run`. The new block runs `dbx connect --here`, so secrets are read in
// that block's own dbx process and never pass through Rex.
package rex

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os/exec"
	"strconv"
	"time"

	"github.com/lsxliron/dbx/internal/config"
)

// Timeouts: rex's own per-request timeout, and dbx's backstop.
const (
	RexTimeout = "2s"
	Backstop   = 3 * time.Second
)

// ErrTimeout means rex didn't answer before the backstop.
var ErrTimeout = errors.New("rex didn't answer in time; a Rex block may still open")

// Opener runs rex. Every field is a seam.
type Opener struct {
	Env    func(string) (string, bool)
	RexBin func() (string, error)
	Run    func(ctx context.Context, bin string, args []string) error
	Self   func() (string, error)
	Getwd  func() (string, error)
}

// ShouldOpen reports whether connect should open a new Rex block.
func (o *Opener) ShouldOpen(cfg config.RexConfig, here, dryRun bool) bool {
	server, _ := o.Env("REX_SERVER")
	return server != "" && cfg.OpenInNewBlock && !here && !dryRun
}

// Args builds the `rex run` arguments.
func (o *Opener) Args(cfg config.RexConfig, alias, configPath, self, wd string, verbose bool, passthrough []string) []string {
	args := []string{"run", "--timeout", RexTimeout, "--interactive", "--cwd", wd}
	if cfg.Placement != "window" {
		args = append(args, "--split", cfg.Placement)
		if block, _ := o.Env("REX_BLOCK"); block != "" {
			args = append(args, "-b", block)
		}
		args = append(args, "--ratio", strconv.Itoa(ratioPercent(cfg.Ratio)))
	}
	args = append(args, "--focus="+strconv.FormatBool(cfg.Focus))
	if cfg.LabelWithAlias {
		args = append(args, "--label", alias)
	}
	args = append(args, "--", self, "connect", "--here", "--pause-on-error", "--config", configPath)
	if verbose {
		args = append(args, "--verbose")
	}
	args = append(args, alias)
	if len(passthrough) > 0 {
		args = append(append(args, "--"), passthrough...)
	}
	return args
}

func ratioPercent(r float64) int {
	return min(max(int(math.Round(r*100)), 1), 99)
}

// Open runs rex to open the connection in a new block. It returns nil,
// ErrTimeout, or an error whose message is the reason.
func (o *Opener) Open(ctx context.Context, cfg config.RexConfig, alias, configPath string, verbose bool, passthrough []string) error {
	bin, err := o.RexBin()
	if err != nil {
		return errors.New("rex isn't on PATH")
	}
	self, err := o.Self()
	if err != nil {
		return fmt.Errorf("can't find dbx's own path: %w", err)
	}
	wd, err := o.Getwd()
	if err != nil {
		return fmt.Errorf("can't read the working directory: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, Backstop)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- o.Run(ctx, bin, o.Args(cfg, alias, configPath, self, wd, verbose, passthrough)) }()
	select {
	case err := <-done:
		if ctx.Err() == context.DeadlineExceeded {
			return ErrTimeout
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("rex run exited with status %d", exitErr.ExitCode())
		}
		return err
	case <-ctx.Done():
		return ErrTimeout
	}
}

// RunCommand is the production Run: rex's stdout and stderr are discarded;
// its exit status is the result.
func RunCommand(ctx context.Context, bin string, args []string) error {
	return exec.CommandContext(ctx, bin, args...).Run()
}
