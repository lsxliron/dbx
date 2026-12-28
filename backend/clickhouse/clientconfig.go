package clickhouse

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/lsxliron/dbx/backend"
)

// clickhouse-client reads CLICKHOUSE_USER only when its own configuration has
// no user, and CLICKHOUSE_PASSWORD only when it has no password or SSH key
// (programs/client/Client.cpp). A connections_credentials entry named after
// the host replaces both. dbx can't pass the password another way without
// putting it in argv, so it warns before exec when the client's config
// would win. The lookup follows clickhouse-client's: --config-file (-C), else
// the first of ./clickhouse-client, $XDG_CONFIG_HOME/clickhouse/config
// (~/.config/clickhouse/config), ~/.clickhouse-client/config and
// /etc/clickhouse-client/config, with .xml, .yaml or .yml; then the files
// merged from <name>.d/ and conf.d/ next to it.

var configExts = []string{".xml", ".yaml", ".yml"}

// Preflight implements backend.Preflighter.
func (ClickHouse) Preflight(be backend.Entry, cmd backend.Command, passthrough []string, env func(string) (string, bool), dir string) []string {
	_, setsUser := cmd.Env["CLICKHOUSE_USER"]
	_, setsPassword := cmd.Env["CLICKHOUSE_PASSWORD"]
	if !setsUser && !setsPassword {
		return nil
	}
	opts := clientOptions(passthrough)
	main := opts.configFile
	if main != "" && !filepath.IsAbs(main) {
		main = filepath.Join(dir, main)
	}
	if main == "" {
		main = findClientConfig(env, dir)
	}
	if main == "" {
		return nil
	}
	target := opts.connection
	if target == "" {
		target = be.(*Entry).hosts[0].Host
	}
	var warnings []string
	for _, f := range append([]string{main}, mergeFiles(main)...) {
		root, err := readClientConfig(f)
		if err != nil {
			continue // the client reports a file it can't read
		}
		for _, key := range overriddenKeys(root, target, setsUser, setsPassword) {
			warnings = append(warnings, fmt.Sprintf("%s sets %s; clickhouse-client uses it instead of the %s dbx provides", f, key.where, key.what))
		}
	}
	return warnings
}

type passthroughOptions struct{ configFile, connection string }

// clientOptions finds --config-file (-C) and --connection among the
// arguments passed through to the client.
func clientOptions(args []string) passthroughOptions {
	var o passthroughOptions
	for i := 0; i < len(args); i++ {
		a := args[i]
		next := func() string {
			if i+1 < len(args) {
				i++
				return args[i]
			}
			return ""
		}
		switch {
		case a == "--config-file" || a == "-C":
			o.configFile = next()
		case strings.HasPrefix(a, "--config-file="):
			o.configFile = strings.TrimPrefix(a, "--config-file=")
		case strings.HasPrefix(a, "-C") && len(a) > 2:
			o.configFile = a[2:]
		case a == "--connection":
			o.connection = next()
		case strings.HasPrefix(a, "--connection="):
			o.connection = strings.TrimPrefix(a, "--connection=")
		}
	}
	return o
}

// findClientConfig returns the config file clickhouse-client loads by
// default, or "" for none.
func findClientConfig(env func(string) (string, bool), dir string) string {
	home, _ := env("HOME")
	bases := []string{filepath.Join(dir, "clickhouse-client")}
	if x, ok := env("XDG_CONFIG_HOME"); ok && x != "" {
		bases = append(bases, filepath.Join(x, "clickhouse", "config"))
	} else if home != "" {
		bases = append(bases, filepath.Join(home, ".config", "clickhouse", "config"))
	}
	if home != "" {
		bases = append(bases, filepath.Join(home, ".clickhouse-client", "config"))
	}
	bases = append(bases, "/etc/clickhouse-client/config")
	for _, b := range bases {
		for _, ext := range configExts {
			if _, err := os.Stat(b + ext); err == nil {
				return b + ext
			}
		}
	}
	return ""
}

// mergeFiles lists the files merged into main: from <name>.d/ and conf.d/
// next to it, .xml, .conf, .yaml and .yml files not starting with a dot,
// sorted by path.
func mergeFiles(main string) []string {
	dirs := []string{strings.TrimSuffix(main, filepath.Ext(main)) + ".d", filepath.Join(filepath.Dir(main), "conf.d")}
	var files []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if seen[d] {
			continue
		}
		seen[d] = true
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			ext := strings.ToLower(filepath.Ext(e.Name()))
			if !e.Type().IsRegular() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			switch ext {
			case ".xml", ".conf", ".yaml", ".yml":
				files = append(files, filepath.Join(d, e.Name()))
			}
		}
	}
	sort.Strings(files)
	return files
}

// node is one element of a client config, XML or YAML alike.
type node struct {
	name string
	text string
	kids []*node
}

func (n *node) children(name string) []*node {
	var out []*node
	for _, k := range n.kids {
		if k.name == name {
			out = append(out, k)
		}
	}
	return out
}

func (n *node) has(name string) bool { return len(n.children(name)) > 0 }

// readClientConfig reads a config file; .yaml and .yml are YAML, anything
// else XML. The root is the XML root element, or the YAML document.
func readClientConfig(path string) (*node, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".yaml", ".yml":
		var v any
		if err := yaml.Unmarshal(data, &v); err != nil {
			return nil, err
		}
		root := &node{}
		addYAML(root, "", v)
		if len(root.kids) == 1 && root.kids[0].name == "" {
			return root.kids[0], nil
		}
		return root, nil
	default:
		return readXML(data)
	}
}

func addYAML(parent *node, name string, v any) {
	switch val := v.(type) {
	case map[string]any:
		n := &node{name: name}
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			addYAML(n, k, val[k])
		}
		parent.kids = append(parent.kids, n)
	case []any: // a list is the element repeated
		for _, item := range val {
			addYAML(parent, name, item)
		}
	default:
		parent.kids = append(parent.kids, &node{name: name, text: fmt.Sprint(val)})
	}
}

func readXML(data []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	var stack []*node
	var root *node
	for {
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &node{name: t.Name.Local}
			if len(stack) > 0 {
				top := stack[len(stack)-1]
				top.kids = append(top.kids, n)
			} else if root == nil {
				root = n
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].text += string(t)
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("no root element")
	}
	return root, nil
}

type overridden struct{ where, what string }

// overriddenKeys lists the config's settings that replace the username or
// password dbx provides, for a connection to target (the host, or the
// --connection name).
func overriddenKeys(root *node, target string, setsUser, setsPassword bool) []overridden {
	var out []overridden
	check := func(n *node, prefix string) {
		if setsUser && n.has("user") {
			out = append(out, overridden{prefix + "user", "username"})
		}
		if setsPassword {
			for _, k := range []string{"password", "ssh_key_file"} {
				if n.has(k) {
					out = append(out, overridden{prefix + k, "password"})
				}
			}
		}
	}
	check(root, "")
	for _, cc := range root.children("connections_credentials") {
		for _, c := range cc.children("connection") {
			for _, name := range c.children("name") {
				if strings.TrimSpace(name.text) == target {
					check(c, "connections_credentials."+target+".")
				}
			}
		}
	}
	return out
}
