package problem

import "testing"

func TestString(t *testing.T) {
	tests := []struct {
		p    Problem
		want string
	}{
		{Errorf("db.x.password", "must be a %s", "reference"), "/c.toml: db.x.password: must be a reference"},
		{Warnf("db.x.hosts", "only the first host is used"), "/c.toml: db.x.hosts: warning: only the first host is used"},
		{Errorf("", "syntax error at line 3, column 1"), "/c.toml: syntax error at line 3, column 1"},
	}
	for _, tt := range tests {
		if got := tt.p.String("/c.toml"); got != tt.want {
			t.Errorf("String = %q, want %q", got, tt.want)
		}
	}
}
