// Package config finds, parses and validates dbx's TOML config file.
package config

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/lsxliron/dbx/internal/exitcode"
)

// Locate finds the config file. The order, first match wins:
//
//  1. flagPath (--config); missing is exitcode.NoConfig.
//  2. $DBX_CONFIG_HOME/config.toml when set and non-empty; it must be
//     absolute (else exitcode.Config); missing is exitcode.NoConfig.
//  3. $XDG_CONFIG_HOME/dbx/config.toml when set, non-empty and absolute;
//     missing falls through.
//  4. ~/.config/dbx/config.toml; missing is exitcode.NoConfig.
//
// checked lists every path looked at, in order.
func Locate(flagPath string, env func(string) (string, bool), home string, exists func(string) bool) (path string, checked []string, err error) {
	if flagPath != "" {
		checked = append(checked, flagPath)
		if exists(flagPath) {
			return flagPath, checked, nil
		}
		return "", checked, notFound(checked, "")
	}
	if dir, ok := env("DBX_CONFIG_HOME"); ok && dir != "" {
		if !filepath.IsAbs(dir) {
			return "", checked, exitcode.New(exitcode.Config, "DBX_CONFIG_HOME must be an absolute path", nil)
		}
		p := filepath.Join(dir, "config.toml")
		checked = append(checked, p)
		if exists(p) {
			return p, checked, nil
		}
		return "", checked, notFound(checked, "")
	}
	if dir, ok := env("XDG_CONFIG_HOME"); ok && dir != "" && filepath.IsAbs(dir) {
		p := filepath.Join(dir, "dbx", "config.toml")
		checked = append(checked, p)
		if exists(p) {
			return p, checked, nil
		}
	}
	p := filepath.Join(home, ".config", "dbx", "config.toml")
	checked = append(checked, p)
	if exists(p) {
		return p, checked, nil
	}
	return "", checked, notFound(checked, fmt.Sprintf("; create %s (see docs/config.example.toml)", p))
}

func notFound(checked []string, hint string) error {
	return exitcode.New(exitcode.NoConfig, fmt.Sprintf("no config file found (checked: %s)%s", strings.Join(checked, ", "), hint), nil)
}
