package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/exitcode"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/ref"
	"github.com/lsxliron/dbx/store"
)

type rawConfig struct {
	Imports     toml.Primitive            `toml:"imports"`
	Log         toml.Primitive            `toml:"log"`
	Rex         toml.Primitive            `toml:"rex"`
	SecretStore map[string]toml.Primitive `toml:"secretStore"`
	DB          map[string]toml.Primitive `toml:"db"`
}

// Load reads and validates the config file at path, and every file it
// imports. Every problem is collected. Any error-severity problem gives an *exitcode.Error with code
// exitcode.Config wrapping a *ProblemsError; otherwise the Config carries the
// warnings.
func Load(path string, dc backend.DecodeContext) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, exitcode.New(exitcode.NoConfig, fmt.Sprintf("can't read %s", path), unwrapPathError(err))
	}
	return Parse(path, data, dc)
}

func unwrapPathError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// Parse validates config text, the contents of the file at path, and reads
// and validates the files it imports. Store names and aliases are shared by
// all the files; [log] and [rex] are read only from the main file.
func Parse(path string, data []byte, dc backend.DecodeContext) (*Config, error) {
	c := newCollector(dc.Home)
	c.root(path, data)
	if hasErrors(c.probs) {
		return nil, fail(path, c.probs)
	}

	cfg := defaults()
	cfg.Path = path
	l := &loader{cfg: cfg, dc: dc, probs: c.probs}
	var main *source
	for _, src := range c.sources {
		cfg.Files = append(cfg.Files, src.path)
		if src.main {
			main = src
		}
	}

	// The library ignores "db = 5" when decoding into a map, so check the
	// shape of the top-level keys here.
	for _, src := range c.sources {
		l.at(src)
		for _, k := range topKeys {
			if k == "imports" {
				continue // checked by the collector
			}
			if t := src.md.Type(k); t != "" && t != "Hash" {
				l.add(problem.Errorf(k, "must be a table"))
			}
		}
		if !src.main {
			for _, k := range []string{"log", "rex"} {
				if src.md.IsDefined(k) {
					l.add(problem.Errorf(k, "is read only from the main config file, %s; move it there", path))
				}
			}
		}
	}
	if hasErrors(l.probs) {
		return nil, fail(path, l.probs)
	}

	// 1–2. Names, family and kind. Each name is defined in one file.
	storeSrc := map[string]*source{}
	dbSrc := map[string]*source{}
	for _, src := range c.sources {
		l.at(src)
		for _, name := range sortedNames(src.raw.SecretStore) {
			if first, ok := storeSrc[name]; ok {
				l.add(problem.Errorf("secretStore."+name, "%s", duplicate("secret store", first.path)))
				continue
			}
			storeSrc[name] = src
		}
		for _, alias := range sortedNames(src.raw.DB) {
			if first, ok := dbSrc[alias]; ok {
				l.add(problem.Errorf("db."+alias, "%s", duplicate("alias", first.path)))
				continue
			}
			dbSrc[alias] = src
		}
	}
	storeNames := sortedKeys(storeSrc)
	aliases := sortedKeys(dbSrc)
	kinds := map[string]store.Store{}
	families := map[string]backend.Backend{}
	for _, name := range storeNames {
		src := storeSrc[name]
		l.at(src)
		where := "secretStore." + name
		if !ref.ValidName(name) {
			l.add(problem.Errorf(where, "store names may contain only letters, digits, '_' and '-'"))
			continue
		}
		l.identify(where, src.raw.SecretStore[name], "kind", store.Names(), func(k string) bool {
			st, ok := store.Lookup(k)
			if ok {
				kinds[name] = st
			}
			return ok
		})
	}
	for _, alias := range aliases {
		src := dbSrc[alias]
		l.at(src)
		where := "db." + alias
		if !ref.ValidName(alias) {
			l.add(problem.Errorf(where, "aliases may contain only letters, digits, '_' and '-'"))
			continue
		}
		l.identify(where, src.raw.DB[alias], "family", backend.Names(), func(f string) bool {
			b, ok := backend.Lookup(f)
			if ok {
				families[alias] = b
			}
			return ok
		})
	}

	// 3. Key spelling, file by file.
	for _, src := range c.sources {
		l.at(src)
		l.addAll(checkKeys(src.md, func(table []string) ([]string, bool) {
			switch len(table) {
			case 0:
				return topKeys, true
			case 1:
				switch table[0] {
				case "imports":
					return importKeys, true
				case "log":
					return logKeys, true
				case "rex":
					return rexKeys, true
				}
				return nil, false // secretStore.<name> and db.<alias>: names, checked above
			case 2:
				switch table[0] {
				// With an unknown family or kind the valid keys aren't
				// known; the unknown value is already reported. A table
				// that duplicates one in another file is already reported
				// too.
				case "secretStore":
					if st, ok := kinds[table[1]]; ok && storeSrc[table[1]] == src {
						return append(append([]string(nil), storeKeys...), st.Keys()...), true
					}
				case "db":
					if b, ok := families[table[1]]; ok && dbSrc[table[1]] == src {
						return append(append([]string(nil), dbKeys...), b.Keys()...), true
					}
				}
			}
			return nil, false // params.* and anything deeper
		}))
	}

	// 4. Top-level tables, from the main file.
	l.at(main)
	l.decodeLog(main.raw.Log)
	l.decodeRex(main.raw.Rex)

	// 5. Stores.
	for _, name := range storeNames {
		st, ok := kinds[name]
		if !ok {
			continue
		}
		src := storeSrc[name]
		l.at(src)
		in, probs := st.Decode(name, src.raw.SecretStore[name], src.md, dc)
		l.addAll(probs)
		if in != nil && !hasErrors(probs) {
			cfg.Stores[name] = in
			cfg.StoreSources[name] = src.path
		}
	}

	// 6. Vault stores on different servers get one token: a warning.
	l.checkVaultServers(storeNames, storeSrc)

	// 7–8. Entries and their credentials.
	for _, alias := range aliases {
		b, ok := families[alias]
		if !ok {
			continue
		}
		src := dbSrc[alias]
		l.at(src)
		l.decodeDB(alias, src.raw.DB[alias], b, storeNames)
	}

	if hasErrors(l.probs) {
		return nil, fail(path, l.probs)
	}
	cfg.Warnings = l.probs
	return cfg, nil
}

func fail(path string, probs []problem.Problem) error {
	return exitcode.New(exitcode.Config, "", &ProblemsError{Path: path, Problems: SortProblems(probs)})
}

// parseProblem reports only the position of a TOML error. The library's
// message can quote the offending text, which may be a pasted password.
func parseProblem(err error) problem.Problem {
	var pe toml.ParseError
	if errors.As(err, &pe) {
		return problem.Errorf("", "syntax error at line %d, column %d", pe.Position.Line, pe.Position.Col)
	}
	return problem.Errorf("", "invalid structure: [log] and [rex] must be tables, and secretStore and db must hold [secretStore.<name>] and [db.<alias>] tables")
}

type loader struct {
	cfg   *Config
	md    toml.MetaData // of the file being read
	file  string        // the file being read, for problems
	dc    backend.DecodeContext
	probs []problem.Problem
}

// at switches the loader to src: its metadata, and its path for problems.
func (l *loader) at(src *source) { l.md, l.file = src.md, src.path }

func (l *loader) add(p problem.Problem) {
	if p.File == "" {
		p.File = l.file
	}
	l.probs = append(l.probs, p)
}

func (l *loader) addAll(ps []problem.Problem) {
	for _, p := range ps {
		l.add(p)
	}
}

// identify reads the plugin-selecting key (family or kind) of a table.
func (l *loader) identify(where string, raw toml.Primitive, key string, registered []string, lookup func(string) bool) bool {
	m, err := backend.Table(l.md, raw)
	if err != nil {
		l.add(problem.Errorf(where, "must be a table"))
		return false
	}
	v, ok := m[key]
	if !ok {
		l.add(problem.Errorf(where+"."+key, "is required; one of: %s", strings.Join(registered, ", ")))
		return false
	}
	s, isStr := v.(string)
	if !isStr {
		l.add(problem.Errorf(where+"."+key, "must be a string; one of: %s", strings.Join(registered, ", ")))
		return false
	}
	if !lookup(s) {
		l.add(problem.Errorf(where+"."+key, "unknown %s %q; one of: %s", key, s, strings.Join(registered, ", ")))
		return false
	}
	return true
}

func (l *loader) table(where string, raw toml.Primitive) (map[string]any, bool) {
	if !l.md.IsDefined(strings.Split(where, ".")...) {
		return nil, false
	}
	m, err := backend.Table(l.md, raw)
	if err != nil {
		l.add(problem.Errorf(where, "must be a table"))
		return nil, false
	}
	return m, true
}

func (l *loader) decodeLog(raw toml.Primitive) {
	m, ok := l.table("log", raw)
	if !ok {
		return
	}
	if v, ok := m["level"]; ok {
		s, isStr := v.(string)
		if !isStr || !contains(logLevels, s) {
			l.add(problem.Errorf("log.level", "must be one of %s", strings.Join(logLevels, ", ")))
		} else {
			l.cfg.Log.Level = s
		}
	}
	if v, ok := m["file"]; ok {
		s, isStr := v.(string)
		switch {
		case !isStr || s == "":
			l.add(problem.Errorf("log.file", "must be a non-empty string"))
		default:
			p := expandHome(s, l.dc.Home)
			if !filepath.IsAbs(p) {
				l.add(problem.Errorf("log.file", "must be an absolute path or start with ~/"))
			} else {
				l.cfg.Log.File = filepath.Clean(p)
			}
		}
	}
}

func (l *loader) decodeRex(raw toml.Primitive) {
	m, ok := l.table("rex", raw)
	if !ok {
		return
	}
	boolKey := func(key string, dst *bool) {
		if v, ok := m[key]; ok {
			if b, isBool := v.(bool); isBool {
				*dst = b
			} else {
				l.add(problem.Errorf("rex."+key, "must be true or false"))
			}
		}
	}
	boolKey("openInNewBlock", &l.cfg.Rex.OpenInNewBlock)
	boolKey("focus", &l.cfg.Rex.Focus)
	boolKey("labelWithAlias", &l.cfg.Rex.LabelWithAlias)
	if v, ok := m["placement"]; ok {
		s, isStr := v.(string)
		if !isStr || !contains(placements, s) {
			l.add(problem.Errorf("rex.placement", "must be one of %s", strings.Join(placements, ", ")))
		} else {
			l.cfg.Rex.Placement = s
		}
	}
	if v, ok := m["ratio"]; ok {
		var f float64
		switch n := v.(type) {
		case float64:
			f = n
		case int64:
			f = float64(n)
		default:
			f = -1
		}
		if !(f > 0 && f < 1) {
			l.add(problem.Errorf("rex.ratio", "must be a number between 0 and 1, exclusive"))
		} else {
			l.cfg.Rex.Ratio = f
		}
	}
}

// checkVaultServers warns, in config check only, when Vault stores use more
// than one server. That is allowed, but dbx has one Vault token (VAULT_TOKEN,
// or the one 'vault login' saved) and sends it to whichever store an entry
// uses; having a token for the right server is up to the user. The warning
// is given once, at the first store on a second server.
func (l *loader) checkVaultServers(storeNames []string, storeSrc map[string]*source) {
	var servers []string // "name: address", one per store
	seen := map[string]bool{}
	second := ""
	for _, name := range storeNames {
		in, ok := l.cfg.Stores[name]
		if !ok {
			continue
		}
		sa, ok := in.(store.ServerAddresser)
		if !ok {
			continue
		}
		servers = append(servers, name+": "+in.Location())
		if addr := sa.ServerAddress(); !seen[addr] {
			seen[addr] = true
			if len(seen) == 2 {
				second = name
			}
		}
	}
	if second == "" {
		return
	}
	l.at(storeSrc[second])
	p := problem.Warnf("secretStore."+second,
		"Vault stores use %d servers (%s). dbx sends the same Vault token to each: VAULT_TOKEN, or the token from `vault login`. Make sure it is valid on the server of the store you connect through; a token saved by `vault login` is refused when VAULT_ADDR names another server",
		len(seen), strings.Join(servers, ", "))
	p.CheckOnly = true
	l.add(p)
}

func (l *loader) decodeDB(alias string, raw toml.Primitive, b backend.Backend, storeNames []string) {
	where := "db." + alias
	m, err := backend.Table(l.md, raw)
	if err != nil {
		return // reported by identify
	}
	db := DB{Alias: alias, Family: b.Name(), Backend: b, Source: l.file}
	start := len(l.probs)

	if v, ok := m["tags"]; ok {
		arr, isArr := v.([]any)
		if !isArr {
			l.add(problem.Errorf(where+".tags", "must be a list of strings"))
		}
		for _, t := range arr {
			s, isStr := t.(string)
			if !isStr || s == "" {
				l.add(problem.Errorf(where+".tags", "must be a list of non-empty strings"))
				break
			}
			db.Tags = append(db.Tags, s)
		}
	}

	entry, probs := b.Decode(alias, raw, l.md, l.dc)
	l.addAll(probs)
	db.Entry = entry

	db.Username = l.credential(where+".username", m, "username", true, storeNames)
	db.Password = l.credential(where+".password", m, "password", false, storeNames)

	if !hasErrors(l.probs[start:]) {
		l.cfg.DBs[alias] = db
	}
}

// credential decodes username or password. Problems never include the value.
func (l *loader) credential(where string, m map[string]any, key string, plainOK bool, storeNames []string) Credential {
	v, ok := m[key]
	if !ok {
		return Credential{}
	}
	s, isStr := v.(string)
	if !isStr {
		l.add(credNotString(where))
		return Credential{}
	}
	if !ref.IsReference(s) {
		if !plainOK {
			l.add(credPlainPassword(where))
			return Credential{}
		}
		return Credential{Set: true, Plain: s}
	}
	name, rest, err := ref.Split(s)
	if err != nil {
		l.add(credBadRef(where, err))
		return Credential{}
	}
	in, defined := l.cfg.Stores[name]
	if !defined {
		if contains(storeNames, name) {
			// The store exists but failed to decode; that is already reported.
			return Credential{}
		}
		l.add(credUnknownStore(where, storeNames))
		return Credential{}
	}
	r, err := in.ParseRef(rest)
	if err != nil {
		l.add(credBadRef(where, err))
		return Credential{}
	}
	return Credential{Set: true, Ref: r, Store: in}
}

func sortedKeys[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func sortedNames(m map[string]toml.Primitive) []string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}
