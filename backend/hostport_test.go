package backend

import "testing"

func TestParseHostPort(t *testing.T) {
	valid := []struct {
		in   string
		want HostPort
		str  string
	}{
		{"localhost", HostPort{"localhost", 0}, "localhost"},
		{"localhost:5432", HostPort{"localhost", 5432}, "localhost:5432"},
		{"[::1]", HostPort{"::1", 0}, "[::1]"},
		{"[::1]:5432", HostPort{"::1", 5432}, "[::1]:5432"},
		{"::1", HostPort{"::1", 0}, "[::1]"},
		{"ch.internal:9000", HostPort{"ch.internal", 9000}, "ch.internal:9000"},
	}
	for _, tt := range valid {
		got, err := ParseHostPort(tt.in)
		if err != nil || got != tt.want {
			t.Errorf("ParseHostPort(%q) = %+v, %v; want %+v", tt.in, got, err, tt.want)
			continue
		}
		if got.String() != tt.str {
			t.Errorf("String() = %q, want %q", got.String(), tt.str)
		}
	}
	invalid := []string{"", ":5432", "host:", "host:0", "host:65536", "host:abc", "[::1", "[::1]5432", "[::1]:", "a,b", "a b", "a'b"}
	for _, in := range invalid {
		if got, err := ParseHostPort(in); err == nil {
			t.Errorf("ParseHostPort(%q) = %+v, want an error", in, got)
		}
	}
}
