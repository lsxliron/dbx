// Package secret holds secret values so they can't be printed by mistake.
package secret

import (
	"fmt"
	"io"
)

const redacted = "[redacted]"

// Value holds a secret. Every formatting and marshalling method returns
// "[redacted]". The text sits behind a pointer, so even printing a struct that
// holds a Value in an unexported field shows an address, never the text.
//
// Only internal/launch may call Reveal.
type Value struct {
	p *string
}

// New wraps s.
func New(s string) Value { return Value{p: &s} }

// Reveal returns the secret text. Only internal/launch may call it.
func (v Value) Reveal() string {
	if v.p == nil {
		return ""
	}
	return *v.p
}

// Empty reports whether the value is unset or empty.
func (v Value) Empty() bool { return v.p == nil || *v.p == "" }

func (v Value) String() string   { return redacted }
func (v Value) GoString() string { return redacted }

// Format makes every verb, including %#v and %q, print "[redacted]".
func (v Value) Format(f fmt.State, verb rune) {
	if verb == 'q' {
		_, _ = io.WriteString(f, `"`+redacted+`"`)
		return
	}
	_, _ = io.WriteString(f, redacted)
}

func (v Value) MarshalText() ([]byte, error) { return []byte(redacted), nil }
func (v Value) MarshalJSON() ([]byte, error) { return []byte(`"` + redacted + `"`), nil }
