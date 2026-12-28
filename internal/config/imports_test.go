package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
)

// writeFiles writes name -> contents under a new temporary directory and
// returns the directory.
func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func loadDir(t *testing.T, dir string) (*Config, error) {
	t.Helper()
	return Load(filepath.Join(dir, "config.toml"), dc(nil))
}

// failDir loads dir/config.toml, expects config errors, and checks each
// want appears in the formatted problems.
func failDir(t *testing.T, dir string, wants ...string) []problem.Problem {
	t.Helper()
	_, err := loadDir(t, dir)
	probs := problemsOf(t, err)
	all := strings.Join(FormatAll(filepath.Join(dir, "config.toml"), probs), "\n")
	for _, w := range wants {
		if !strings.Contains(all, w) {
			t.Errorf("problems don't contain %q:\n%s", w, all)
		}
	}
	return probs
}

const vaultStore = `
[secretStore.myVault]
kind = "vault"
url = "http://localhost:8200"
mountPath = "secret"
`

func TestImports(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"config.toml": `
[log]
level = "debug"

[imports]
paths = ["dev.toml", "envs/prod.toml"]
` + vaultStore + `
[db.main]
family = "postgres"
hosts = ["localhost:5432"]
`,
		"dev.toml": `
[db.devdb]
family = "postgres"
hosts = ["dev.internal:5432"]
tags = ["dev"]
password = "myVault://db/dev#password"
`,
		"envs/prod.toml": `
[imports]
paths = ["../shared/*.toml"]

[db.proddb]
family = "clickhouse"
hosts = ["ch.prod:9000"]
username = "myVault://db/prod#username"
`,
		"shared/a.toml":  "[db.shared_a]\nfamily = \"postgres\"\nhosts = [\"a:5432\"]\n",
		"shared/b.toml":  "[db.shared_b]\nfamily = \"postgres\"\nhosts = [\"b:5432\"]\n",
		"shared/x.notml": "this isn't TOML and isn't matched",
	})
	cfg, err := loadDir(t, dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	got := sortedKeys(cfg.DBs)
	if want := []string{"devdb", "main", "proddb", "shared_a", "shared_b"}; !slices.Equal(got, want) {
		t.Errorf("aliases = %v, want %v", got, want)
	}
	// Files in the order read: depth first, glob matches in name order.
	wantFiles := []string{"config.toml", "dev.toml", "envs/prod.toml", "shared/a.toml", "shared/b.toml"}
	for i := range wantFiles {
		wantFiles[i] = filepath.Join(dir, wantFiles[i])
	}
	if !slices.Equal(cfg.Files, wantFiles) {
		t.Errorf("Files = %v, want %v", cfg.Files, wantFiles)
	}
	if cfg.Path != wantFiles[0] {
		t.Errorf("Path = %q", cfg.Path)
	}
	// Each entry knows its file; references reach a store in another file.
	for alias, file := range map[string]string{"main": "config.toml", "devdb": "dev.toml", "proddb": "envs/prod.toml", "shared_b": "shared/b.toml"} {
		if src := cfg.DBs[alias].Source; src != filepath.Join(dir, file) {
			t.Errorf("%s.Source = %q, want %s", alias, src, file)
		}
	}
	if got := cfg.StoreSources["myVault"]; got != wantFiles[0] {
		t.Errorf("myVault's source = %q, want the main file", got)
	}
	if !cfg.DBs["devdb"].Password.IsRef() || !cfg.DBs["proddb"].Username.IsRef() {
		t.Error("references to the main file's store weren't resolved")
	}
	if cfg.Log.Level != "debug" {
		t.Errorf("log level = %q", cfg.Log.Level)
	}
}

func TestImportPaths(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "home.toml"), []byte("[db.fromhome]\nfamily = \"postgres\"\nhosts = [\"h:1\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	abs := writeFiles(t, map[string]string{"abs.toml": "[db.fromabs]\nfamily = \"postgres\"\nhosts = [\"h:1\"]\n"})
	dir := writeFiles(t, map[string]string{
		"config.toml": `[imports]
paths = ["~/home.toml", "` + filepath.Join(abs, "abs.toml") + `", "./same.toml", "same.toml", "link.toml"]
`,
		"same.toml": "[db.same]\nfamily = \"postgres\"\nhosts = [\"h:1\"]\n",
	})
	// A symlink to a file already read isn't read twice.
	if err := os.Symlink(filepath.Join(dir, "same.toml"), filepath.Join(dir, "link.toml")); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(filepath.Join(dir, "config.toml"), backendDC(home))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := sortedKeys(cfg.DBs); !slices.Equal(got, []string{"fromabs", "fromhome", "same"}) {
		t.Errorf("aliases = %v", got)
	}
	if len(cfg.Files) != 4 {
		t.Errorf("Files = %v, want 4 files", cfg.Files)
	}
}

func TestImportErrors(t *testing.T) {
	db := func(alias string) string {
		return "[db." + alias + "]\nfamily = \"postgres\"\nhosts = [\"h:1\"]\n"
	}
	t.Run("missing file", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"config.toml": "[imports]\npaths = [\"nope.toml\"]\n"})
		failDir(t, dir, "config.toml: imports.paths: can't read "+filepath.Join(dir, "nope.toml")+": no such file or directory")
	})
	t.Run("cycle", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"a.toml\"]\n",
			"a.toml":      "[imports]\npaths = [\"b.toml\"]\n",
			"b.toml":      "[imports]\npaths = [\"a.toml\"]\n",
		})
		real, _ := filepath.EvalSymlinks(dir)
		failDir(t, dir, "b.toml: imports.paths: import cycle: "+filepath.Join(real, "a.toml")+" -> "+filepath.Join(real, "b.toml")+" -> "+filepath.Join(real, "a.toml"))
	})
	t.Run("importing the main file", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"a.toml\"]\n",
			"a.toml":      "[imports]\npaths = [\"config.toml\"]\n",
		})
		failDir(t, dir, "a.toml: imports.paths: import cycle:")
	})
	t.Run("syntax error in an import names that file", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"bad.toml\"]\n",
			"bad.toml":    "[db.x]\npassword = \"hunter2\n",
		})
		probs := failDir(t, dir, filepath.Join(dir, "bad.toml")+": syntax error at line 2")
		for _, p := range probs {
			if strings.Contains(p.Msg, "hunter2") {
				t.Errorf("problem echoes the text: %v", p)
			}
		}
	})
	t.Run("duplicate alias and store", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"a.toml\"]\n" + vaultStore + db("x"),
			"a.toml":      vaultStore + db("x") + db("y"),
		})
		main := filepath.Join(dir, "config.toml")
		failDir(t, dir,
			"a.toml: db.x: is also defined in "+main+"; each alias must be defined once",
			"a.toml: secretStore.myVault: is also defined in "+main+"; each secret store must be defined once")
	})
	t.Run("log and rex only in the main file", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"a.toml\"]\n",
			"a.toml":      "[log]\nlevel = \"debug\"\n[rex]\nfocus = false\n",
		})
		failDir(t, dir, "a.toml: log: is read only from the main config file", "a.toml: rex: is read only from the main config file")
	})
	t.Run("problems in an import name that file", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml": "[imports]\npaths = [\"a.toml\"]\n" + db("ok"),
			"a.toml":      "[db.bad]\nfamily = \"postgres\"\nhost = [\"h:1\"]\npassword = \"plain\"\n",
		})
		failDir(t, dir,
			filepath.Join(dir, "a.toml")+": db.bad.host: unknown key",
			filepath.Join(dir, "a.toml")+": db.bad.password: must be a reference")
	})
	t.Run("bad imports values", func(t *testing.T) {
		for text, want := range map[string]string{
			"imports = [\"a.toml\"]\n":          "imports: must be a table: write [imports] with paths",
			"[imports]\npaths = \"a.toml\"\n":   "imports.paths: must be a list of file paths",
			"[imports]\npaths = [\"\"]\n":       "imports.paths: must be a list of non-empty file paths",
			"[imports]\npaths = [1]\n":          "imports.paths: must be a list of non-empty file paths",
			"[imports]\npath = [\"a.toml\"]\n":  "imports.path: unknown key",
			"[imports]\npaths = [\"[.toml\"]\n": "imports.paths: invalid pattern",
		} {
			dir := writeFiles(t, map[string]string{"config.toml": text})
			failDir(t, dir, want)
		}
	})
	t.Run("glob matching nothing is a warning", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{"config.toml": "[imports]\npaths = [\"conf.d/*.toml\"]\n" + db("x")})
		cfg, err := loadDir(t, dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0].String(cfg.Path), `config.toml: imports.paths: warning: "conf.d/*.toml" matches no files`) {
			t.Errorf("warnings = %v", cfg.Warnings)
		}
	})
	t.Run("a glob skips the file it is in", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml":   "[imports]\npaths = [\"*.toml\"]\n" + db("main"),
			"prod.toml":     db("prod"),
			"conf.d/a.toml": "[imports]\npaths = [\"*.toml\"]\n" + db("a"), // matches only itself
		})
		cfg, err := loadDir(t, dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if got := sortedKeys(cfg.DBs); !slices.Equal(got, []string{"main", "prod"}) {
			t.Errorf("aliases = %v", got)
		}
		// A glob that matches only its own file matches nothing.
		dir = writeFiles(t, map[string]string{
			"config.toml":   "[imports]\npaths = [\"conf.d/*.toml\"]\n" + db("main"),
			"conf.d/a.toml": "[imports]\npaths = [\"*.toml\"]\n" + db("a"),
		})
		cfg, err = loadDir(t, dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0].String(cfg.Path), `a.toml: imports.paths: warning: "*.toml" matches no files`) {
			t.Errorf("warnings = %v", cfg.Warnings)
		}
	})
	t.Run("a glob reaching back to an importing file is a cycle", func(t *testing.T) {
		dir := writeFiles(t, map[string]string{
			"config.toml":   "[imports]\npaths = [\"conf.d/*.toml\"]\n" + db("main"),
			"conf.d/a.toml": "[imports]\npaths = [\"../*.toml\"]\n" + db("a"),
		})
		failDir(t, dir, "a.toml: imports.paths: import cycle:")
	})
	// The folders an import is relative to are literal, even when their
	// names look like glob syntax. A folder [team] would otherwise be a
	// character class matching the folders t, e, a and m.
	t.Run("glob characters in the config's folder", func(t *testing.T) {
		root := writeFiles(t, map[string]string{
			"[team]/config.toml":     "[imports]\npaths = [\"prod.toml\", \"conf.d/*.toml\", \"../*?/x.toml\"]\n",
			"[team]/prod.toml":       db("prod"),
			"[team]/conf.d/dev.toml": db("dev"),
			"t/prod.toml":            db("wrongprod"),
			"t/conf.d/other.toml":    db("wrongdev"),
			"ab/x.toml":              db("xab"),
		})
		cfg, err := Load(filepath.Join(root, "[team]", "config.toml"), backendDC(t.TempDir()))
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		// "../*?/x.toml" is the user's own pattern: it still matches ab/.
		if got := sortedKeys(cfg.DBs); !slices.Equal(got, []string{"dev", "prod", "xab"}) {
			t.Errorf("aliases = %v, want dev, prod, xab", got)
		}
		if len(cfg.Warnings) != 0 {
			t.Errorf("warnings = %v", cfg.Warnings)
		}
		// A literal import that doesn't exist is an error, not a warning.
		root = writeFiles(t, map[string]string{
			"[team]/config.toml": "[imports]\npaths = [\"missing.toml\"]\n",
			"t/missing.toml":     db("wrong"),
		})
		_, err = Load(filepath.Join(root, "[team]", "config.toml"), backendDC(t.TempDir()))
		if err == nil || !strings.Contains(err.Error(), "missing.toml") {
			t.Errorf("missing literal import: err = %v", err)
		}
	})

	t.Run("glob characters in the home folder", func(t *testing.T) {
		root := writeFiles(t, map[string]string{
			"h[1]/p.toml":        db("p"),
			"h[1]/conf.d/c.toml": db("c"),
			"h1/p.toml":          db("wrongp"),
			"h1/conf.d/w.toml":   db("wrongc"),
		})
		home := filepath.Join(root, "h[1]")
		cfg, err := Parse("/elsewhere/config.toml", []byte("[imports]\npaths = [\"~/p.toml\", \"~/conf.d/*.toml\"]\n"), backendDC(home))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := sortedKeys(cfg.DBs); !slices.Equal(got, []string{"c", "p"}) {
			t.Errorf("aliases = %v, want c, p", got)
		}
	})

	t.Run("a ~/ glob", func(t *testing.T) {
		home := writeFiles(t, map[string]string{
			".config/dbx/conf.d/dev.toml":  db("dev"),
			".config/dbx/conf.d/prod.toml": db("prod"),
			".config/dbx/conf.d/notes.md":  "not toml",
		})
		if err := os.Mkdir(filepath.Join(home, ".config/dbx/conf.d/dir.toml"), 0o755); err != nil {
			t.Fatal(err)
		}
		cfg, err := Parse("/elsewhere/config.toml", []byte("[imports]\npaths = [\"~/.config/dbx/conf.d/*.toml\"]\n"), backendDC(home))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if got := sortedKeys(cfg.DBs); !slices.Equal(got, []string{"dev", "prod"}) {
			t.Errorf("aliases = %v", got)
		}
		if len(cfg.Files) != 3 || !strings.HasSuffix(cfg.Files[1], "conf.d/dev.toml") || !strings.HasSuffix(cfg.Files[2], "conf.d/prod.toml") {
			t.Errorf("Files = %v, want dev.toml then prod.toml", cfg.Files)
		}
	})
	t.Run("no imports table", func(t *testing.T) {
		cfg := mustLoad(t, db("x"), nil)
		if !slices.Equal(cfg.Files, []string{"/c.toml"}) || cfg.DBs["x"].Source != "/c.toml" {
			t.Errorf("Files %v, Source %q", cfg.Files, cfg.DBs["x"].Source)
		}
	})
}

func TestFiles(t *testing.T) {
	dir := writeFiles(t, map[string]string{
		"config.toml": "[imports]\npaths = [\"a.toml\", \"bad.toml\", \"missing.toml\"]\n[db.x]\nfamily = 5\n",
		"a.toml":      "[imports]\npaths = [\"b.toml\"]\n",
		"b.toml":      "",
		"bad.toml":    "x = [",
	})
	main := filepath.Join(dir, "config.toml")
	raw, _ := os.ReadFile(main)
	files, probs := Files(main, raw, "")
	want := []string{main, filepath.Join(dir, "a.toml"), filepath.Join(dir, "b.toml"), filepath.Join(dir, "bad.toml")}
	if !slices.Equal(files, want) {
		t.Errorf("files = %v, want %v", files, want)
	}
	all := strings.Join(FormatAll(main, probs), "\n")
	if !strings.Contains(all, "missing.toml: no such file") || !strings.Contains(all, "bad.toml: syntax error") {
		t.Errorf("problems:\n%s", all)
	}
	// The contents aren't validated: family = 5 isn't reported.
	if strings.Contains(all, "family") {
		t.Errorf("Files validated the contents:\n%s", all)
	}
}

func backendDC(home string) backend.DecodeContext {
	d := dc(nil)
	d.Home = home
	return d
}
