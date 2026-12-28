package secret

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

const marker = "hunter2-SECRET-MARKER"

type exported struct{ V Value }
type unexported struct{ v Value }
type withPtr struct{ V *Value }

func TestNeverPrintsText(t *testing.T) {
	v := New(marker)
	cases := map[string]string{
		"%v":                fmt.Sprintf("%v", v),
		"%s":                fmt.Sprintf("%s", v),
		"%+v":               fmt.Sprintf("%+v", v),
		"%#v":               fmt.Sprintf("%#v", v),
		"%q":                fmt.Sprintf("%q", v),
		"%x":                fmt.Sprintf("%x", v),
		"Sprint":            fmt.Sprint(v),
		"pointer":           fmt.Sprintf("%v", &v),
		"exported field":    fmt.Sprintf("%+v", exported{v}),
		"exported field #v": fmt.Sprintf("%#v", exported{v}),
		"unexported field":  fmt.Sprintf("%+v", unexported{v}),
		"unexported #v":     fmt.Sprintf("%#v", unexported{v}),
		"pointer field":     fmt.Sprintf("%+v", withPtr{&v}),
		"map value":         fmt.Sprintf("%v", map[string]Value{"k": v}),
		"slice":             fmt.Sprintf("%v", []Value{v}),
	}
	for name, out := range cases {
		if strings.Contains(out, marker) {
			t.Errorf("%s: output contains the secret: %q", name, out)
		}
	}
}

func TestJSON(t *testing.T) {
	v := New(marker)
	b, err := json.Marshal(map[string]any{"v": v, "s": exported{v}})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if strings.Contains(string(b), marker) {
		t.Errorf("JSON contains the secret: %s", b)
	}
	if !json.Valid(b) {
		t.Errorf("invalid JSON: %s", b)
	}
	var back map[string]any
	if err := json.Unmarshal(b, &back); err != nil || back["v"] != "[redacted]" {
		t.Errorf("round trip = %v, %v", back, err)
	}
}

func TestLogrusField(t *testing.T) {
	for _, f := range []logrus.Formatter{&logrus.TextFormatter{DisableColors: true}, &logrus.JSONFormatter{}} {
		var buf bytes.Buffer
		l := logrus.New()
		l.Out = &buf
		l.Formatter = f
		l.WithField("password", New(marker)).Info("hello")
		if strings.Contains(buf.String(), marker) {
			t.Errorf("%T output contains the secret: %s", f, buf.String())
		}
	}
}

func TestReveal(t *testing.T) {
	if got := New(marker).Reveal(); got != marker {
		t.Errorf("Reveal = %q", got)
	}
	var zero Value
	if zero.Reveal() != "" || !zero.Empty() || !New("").Empty() || New("x").Empty() {
		t.Error("zero/empty handling is wrong")
	}
}
