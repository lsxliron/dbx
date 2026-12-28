package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
)

// source is one config file: the main file or an imported one.
type source struct {
	path string
	md   toml.MetaData
	raw  rawConfig
	main bool
}

// collector reads the main config file and, following [imports], every file
// it imports, depth first. Each file is read once; a file that imports
// itself, directly or through others, is an error.
type collector struct {
	home    string
	sources []*source
	seen    map[string]bool // canonical paths of the files read
	probs   []problem.Problem
}

func newCollector(home string) *collector {
	return &collector{home: home, seen: map[string]bool{}}
}

func (c *collector) errorf(file, where, format string, args ...any) {
	p := problem.Errorf(where, format, args...)
	p.File = file
	c.probs = append(c.probs, p)
}

func (c *collector) warnf(file, where, format string, args ...any) {
	p := problem.Warnf(where, format, args...)
	p.File = file
	c.probs = append(c.probs, p)
}

// root adds the main config file.
func (c *collector) root(path string, data []byte) {
	key := canonical(path)
	c.seen[key] = true
	c.file(path, data, true, []string{key})
}

// file parses one file and follows its imports. chain holds the canonical
// paths from the main file down to this one, to find cycles.
func (c *collector) file(path string, data []byte, main bool, chain []string) {
	var raw rawConfig
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		p := parseProblem(err)
		p.File = path
		c.probs = append(c.probs, p)
		return
	}
	c.sources = append(c.sources, &source{path: path, md: md, raw: raw, main: main})

	for _, f := range c.importPaths(path, md, raw.Imports) {
		key := canonical(f)
		if i := slices.Index(chain, key); i >= 0 {
			c.errorf(path, "imports.paths", "import cycle: %s", strings.Join(append(slices.Clone(chain[i:]), key), " -> "))
			continue
		}
		if c.seen[key] {
			continue // already read through another import
		}
		c.seen[key] = true
		data, err := os.ReadFile(f)
		if err != nil {
			c.errorf(path, "imports.paths", "can't read %s: %v", f, unwrapPathError(err))
			continue
		}
		c.file(f, data, false, append(slices.Clone(chain), key))
	}
}

// importPaths reads [imports] paths and returns the files they name, in
// order. Relative paths are relative to the importing file's directory;
// "~/" is the home directory; a path with *, ? or [ is a glob, whose
// matches are read in name order. A glob skips directories and the
// importing file itself, so "*.toml" beside config.toml doesn't import
// config.toml; a file that names itself without a glob is a cycle.
func (c *collector) importPaths(path string, md toml.MetaData, prim toml.Primitive) []string {
	if !md.IsDefined("imports") {
		return nil
	}
	if t := md.Type("imports"); t != "Hash" {
		c.errorf(path, "imports", "must be a table: write [imports] with paths = [\"<file>\", ...]")
		return nil
	}
	m, err := backend.Table(md, prim)
	if err != nil {
		c.errorf(path, "imports", "must be a table")
		return nil
	}
	v, ok := m["paths"]
	if !ok {
		return nil
	}
	list, isList := v.([]any)
	if !isList {
		c.errorf(path, "imports.paths", "must be a list of file paths")
		return nil
	}
	dir := filepath.Dir(path)
	var files []string
	for _, item := range list {
		s, isStr := item.(string)
		if !isStr || strings.TrimSpace(s) == "" {
			c.errorf(path, "imports.paths", "must be a list of non-empty file paths")
			return nil
		}
		p, glob := importPath(s, dir, c.home)
		if !glob {
			files = append(files, p)
			continue
		}
		matches, err := filepath.Glob(p)
		if err != nil {
			c.errorf(path, "imports.paths", "invalid pattern %q", s)
			continue
		}
		self := canonical(path)
		var found []string
		for _, m := range matches {
			if fi, err := os.Stat(m); err == nil && !fi.IsDir() && canonical(m) != self {
				found = append(found, m)
			}
		}
		if len(found) == 0 {
			c.warnf(path, "imports.paths", "%q matches no files", s)
		}
		files = append(files, found...)
	}
	return files
}

// importPath turns one import into a file path, or into a glob pattern when
// the import itself has glob syntax (*, ? or [). Only the characters the
// user wrote count: the folder of the importing file, and the home folder
// for ~/, are taken literally, so a folder such as /configs/[team] doesn't
// turn "prod.toml" into a pattern. In a pattern they are escaped.
func importPath(s, dir, home string) (p string, glob bool) {
	glob = strings.ContainsAny(s, "*?[")
	base := func(b string) string {
		if glob {
			return escapeGlob(b)
		}
		return b
	}
	switch {
	case s == "~":
		p = home
	case strings.HasPrefix(s, "~/"):
		p = filepath.Join(base(home), s[2:])
	case filepath.IsAbs(s):
		p = s
	default:
		p = filepath.Join(base(dir), s)
	}
	return filepath.Clean(p), glob
}

// escapeGlob escapes the characters filepath.Match treats specially, so s
// matches only itself. (dbx doesn't run on Windows, where filepath.Match
// has no escapes.)
func escapeGlob(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune(`*?[\`, r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// canonical identifies a file regardless of how its path is spelled.
func canonical(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// Files returns the main config file and every file it imports, in the
// order they are read, without validating their contents, for 'config
// show'. probs reports imports that can't be followed and files that don't
// parse.
func Files(path string, data []byte, home string) (files []string, probs []problem.Problem) {
	c := newCollector(home)
	c.root(path, data)
	files = []string{path}
	for _, s := range c.sources {
		if s.path != path {
			files = append(files, s.path)
		}
	}
	// A file that doesn't parse isn't in sources, but its text can still
	// be shown.
	for _, p := range c.probs {
		if p.Where == "" && p.File != path && !slices.Contains(files, p.File) {
			files = append(files, p.File)
		}
	}
	return files, c.probs
}

// duplicate is the message for a name defined in two files.
func duplicate(kind, first string) string {
	return fmt.Sprintf("is also defined in %s; each %s must be defined once", first, kind)
}
