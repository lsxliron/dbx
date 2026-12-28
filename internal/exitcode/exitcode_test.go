package exitcode

import (
	"errors"
	"fmt"
	"testing"
)

func TestCodeOf(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want int
	}{
		{"nil", nil, OK},
		{"plain error", errors.New("boom"), Internal},
		{"exitcode error", New(Auth, "no token", nil), Auth},
		{"wrapped", fmt.Errorf("outer: %w", New(NoBinary, "psql not found", nil)), NoBinary},
		{"nested: first wins", New(Config, "config", New(Auth, "inner", nil)), Config},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CodeOf(tt.err); got != tt.want {
				t.Errorf("CodeOf = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestErrorString(t *testing.T) {
	inner := errors.New("inner")
	tests := []struct {
		err  *Error
		want string
	}{
		{New(Usage, "bad flag", nil), "bad flag"},
		{New(Usage, "bad flag", inner), "bad flag: inner"},
		{New(Usage, "", inner), "inner"},
	}
	for _, tt := range tests {
		if got := tt.err.Error(); got != tt.want {
			t.Errorf("Error() = %q, want %q", got, tt.want)
		}
	}
	if !errors.Is(New(Usage, "x", inner), inner) {
		t.Error("Unwrap doesn't expose the inner error")
	}
}
