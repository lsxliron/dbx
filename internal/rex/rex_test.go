package rex

import (
	"context"
	"errors"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lsxliron/dbx/internal/config"
)

func opener(env map[string]string, run func(context.Context, string, []string) error) *Opener {
	return &Opener{
		Env:    func(k string) (string, bool) { v, ok := env[k]; return v, ok },
		RexBin: func() (string, error) { return "/usr/bin/rex", nil },
		Run:    run,
		Self:   func() (string, error) { return "/bin/dbx", nil },
		Getwd:  func() (string, error) { return "/work", nil },
	}
}

func defaults() config.RexConfig {
	return config.RexConfig{OpenInNewBlock: true, Placement: "right", Ratio: 0.5, Focus: true, LabelWithAlias: true}
}

func TestShouldOpen(t *testing.T) {
	off := defaults()
	off.OpenInNewBlock = false
	tests := []struct {
		env          map[string]string
		cfg          config.RexConfig
		here, dryRun bool
		want         bool
	}{
		{map[string]string{"REX_SERVER": "s"}, defaults(), false, false, true},
		{nil, defaults(), false, false, false},
		{map[string]string{"REX_SERVER": ""}, defaults(), false, false, false},
		{map[string]string{"REX_SERVER": "s"}, off, false, false, false},
		{map[string]string{"REX_SERVER": "s"}, defaults(), true, false, false},
		{map[string]string{"REX_SERVER": "s"}, defaults(), false, true, false},
	}
	for i, tt := range tests {
		if got := opener(tt.env, nil).ShouldOpen(tt.cfg, tt.here, tt.dryRun); got != tt.want {
			t.Errorf("case %d: got %v", i, got)
		}
	}
}

func TestArgs(t *testing.T) {
	inner := []string{"--", "/bin/dbx", "connect", "--here", "--pause-on-error", "--config", "/c.toml"}
	tests := []struct {
		name    string
		env     map[string]string
		mod     func(*config.RexConfig)
		verbose bool
		pass    []string
		want    []string
	}{
		{"right with block", map[string]string{"REX_BLOCK": "b7"}, nil, false, nil,
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--split", "right", "-b", "b7", "--ratio", "50", "--focus=true", "--label", "mydb1"}, inner, []string{"mydb1"})},
		{"below without block", nil, func(c *config.RexConfig) { c.Placement = "below"; c.Ratio = 0.333 }, false, nil,
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--split", "below", "--ratio", "33", "--focus=true", "--label", "mydb1"}, inner, []string{"mydb1"})},
		{"window", map[string]string{"REX_BLOCK": "b7"}, func(c *config.RexConfig) { c.Placement = "window" }, false, nil,
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--focus=true", "--label", "mydb1"}, inner, []string{"mydb1"})},
		{"no focus, no label, verbose, passthrough", nil, func(c *config.RexConfig) { c.Focus = false; c.LabelWithAlias = false }, true, []string{"-c", "select 1"},
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--split", "right", "--ratio", "50", "--focus=false"}, inner, []string{"--verbose", "mydb1", "--", "-c", "select 1"})},
		{"ratio clamped high", nil, func(c *config.RexConfig) { c.Ratio = 0.999 }, false, nil,
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--split", "right", "--ratio", "99", "--focus=true", "--label", "mydb1"}, inner, []string{"mydb1"})},
		{"ratio clamped low", nil, func(c *config.RexConfig) { c.Ratio = 0.001 }, false, nil,
			cat([]string{"run", "--timeout", "2s", "--interactive", "--cwd", "/work", "--split", "right", "--ratio", "1", "--focus=true", "--label", "mydb1"}, inner, []string{"mydb1"})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := defaults()
			if tt.mod != nil {
				tt.mod(&cfg)
			}
			var got []string
			o := opener(tt.env, func(_ context.Context, bin string, args []string) error {
				if bin != "/usr/bin/rex" {
					t.Errorf("bin = %q", bin)
				}
				got = args
				return nil
			})
			if err := o.Open(context.Background(), cfg, "mydb1", "/c.toml", tt.verbose, tt.pass); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("args =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

func cat(parts ...[]string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func TestFailures(t *testing.T) {
	o := opener(nil, nil)
	o.RexBin = func() (string, error) { return "", exec.ErrNotFound }
	if err := o.Open(context.Background(), defaults(), "a", "/c", false, nil); err == nil || !strings.Contains(err.Error(), "rex isn't on PATH") {
		t.Errorf("missing rex: %v", err)
	}

	o = opener(nil, func(ctx context.Context, _ string, _ []string) error {
		return exec.CommandContext(ctx, "sh", "-c", "exit 3").Run()
	})
	if err := o.Open(context.Background(), defaults(), "a", "/c", false, nil); err == nil || !strings.Contains(err.Error(), "status 3") {
		t.Errorf("non-zero exit: %v", err)
	}

	o = opener(nil, func(ctx context.Context, _ string, _ []string) error {
		time.Sleep(10 * time.Second) // ignores ctx, like a hung child
		return nil
	})
	start := time.Now()
	err := o.Open(context.Background(), defaults(), "a", "/c", false, nil)
	if !errors.Is(err, ErrTimeout) || !strings.Contains(err.Error(), "a Rex block may still open") {
		t.Errorf("blocking run: %v", err)
	}
	if d := time.Since(start); d > Backstop+time.Second {
		t.Errorf("took %v", d)
	}

	o = opener(nil, nil)
	o.Self = func() (string, error) { return "", errors.New("no") }
	if err := o.Open(context.Background(), defaults(), "a", "/c", false, nil); err == nil {
		t.Error("Self failure ignored")
	}
	o = opener(nil, nil)
	o.Getwd = func() (string, error) { return "", errors.New("no") }
	if err := o.Open(context.Background(), defaults(), "a", "/c", false, nil); err == nil {
		t.Error("Getwd failure ignored")
	}
}
