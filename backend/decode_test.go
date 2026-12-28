package backend

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func table(t *testing.T, body string) map[string]any {
	t.Helper()
	var raw struct{ T toml.Primitive }
	md, err := toml.Decode("[t]\n"+body, &raw)
	if err != nil {
		t.Fatalf("toml: %v", err)
	}
	m, err := Table(md, raw.T)
	if err != nil {
		t.Fatalf("Table: %v", err)
	}
	return m
}

func TestDecodeHosts(t *testing.T) {
	hosts, probs := DecodeHosts("w", table(t, `hosts = ["a:1", "[::1]"]`))
	if len(probs) != 0 || !reflect.DeepEqual(hosts, []HostPort{{"a", 1}, {"::1", 0}}) {
		t.Errorf("hosts = %v, %v", hosts, probs)
	}
	for _, body := range []string{``, `hosts = []`, `hosts = "a"`, `hosts = [1, "a"]`, `hosts = ["a:0"]`} {
		if _, probs := DecodeHosts("w", table(t, body)); len(probs) == 0 {
			t.Errorf("%q: no problem", body)
		}
	}
}

func TestDecodeString(t *testing.T) {
	if s, p := DecodeString("w", table(t, `d = "x"`), "d"); s != "x" || p != nil {
		t.Errorf("got %q %v", s, p)
	}
	if s, p := DecodeString("w", table(t, ``), "d"); s != "" || p != nil {
		t.Errorf("missing: %q %v", s, p)
	}
	if _, p := DecodeString("w", table(t, `d = 1`), "d"); len(p) != 1 {
		t.Errorf("non-string: %v", p)
	}
}

func TestDecodeParams(t *testing.T) {
	rules := ParamRules{Reserved: []string{"user"}}
	got, probs := DecodeParams("w", table(t, `params = { a = "x", b = 2 }`), rules)
	if len(probs) != 0 || !reflect.DeepEqual(got, map[string]any{"a": "x", "b": int64(2)}) {
		t.Errorf("params = %v, %v", got, probs)
	}
	if got, probs := DecodeParams("w", table(t, ``), rules); len(got) != 0 || probs != nil {
		t.Errorf("missing params = %v %v", got, probs)
	}
	bad := []struct {
		body  string
		rules ParamRules
	}{
		{`params = { USER = "x" }`, rules},
		{`params = { a = true }`, rules},
		{`params = { a = 1.5 }`, rules},
		{`params = { a = 1.5 }`, ParamRules{AllowBool: true}},
		{`params = 1`, rules},
	}
	for _, b := range bad {
		if _, probs := DecodeParams("w", table(t, b.body), b.rules); len(probs) != 1 {
			t.Errorf("%q: problems %v", b.body, probs)
		}
	}
	// Names that could add or change another setting in a connection
	// string or command line are rejected, and the problem names them.
	for _, body := range []string{
		`params = { "" = "x" }`,
		`params = { "a b" = "x" }`,
		`params = { "host=evil sslmode" = "x" }`,
		`params = { "a\tb" = "x" }`,
		`params = { "a\nb" = 1 }`,
		`params = { "a\u000bb" = "x" }`,
		`params = { "a\fb" = "x" }`,
		`params = { "a\rb" = "x" }`,
		`params = { "a\u0000b" = "x" }`,
	} {
		got, probs := DecodeParams("w", table(t, body), rules)
		if len(probs) != 1 || len(got) != 0 || probs[0].Where != "w" || !strings.Contains(probs[0].Msg, "parameter name ") {
			t.Errorf("%s: params %v, problems %v", body, got, probs)
		}
	}
	// Each bad name gets its own problem, naming it; good names are kept.
	got, probs = DecodeParams("w", table(t, `params = { "a b" = "x", "c=d" = "y", ok_name = "z", "dash-ed" = 1 }`), rules)
	if len(probs) != 2 || !strings.Contains(probs[0].Msg, `"a b"`) || !strings.Contains(probs[1].Msg, `"c=d"`) {
		t.Errorf("two bad names: %v", probs)
	}
	if !reflect.DeepEqual(got, map[string]any{"ok_name": "z", "dash-ed": int64(1)}) {
		t.Errorf("good names dropped: %v", got)
	}
	if got, probs := DecodeParams("w", table(t, `params = { a = true }`), ParamRules{AllowBool: true}); len(probs) != 0 || got["a"] != true {
		t.Errorf("bool: %v %v", got, probs)
	}
	if keys := SortedParamKeys(map[string]any{"b": 1, "a": 2}); !reflect.DeepEqual(keys, []string{"a", "b"}) {
		t.Errorf("SortedParamKeys = %v", keys)
	}
}
