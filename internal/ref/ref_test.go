package ref

import (
	"strings"
	"testing"
)

func TestSplitValid(t *testing.T) {
	tests := []struct{ in, store, rest string }{
		{"myVault://db/mydb1#password", "myVault", "db/mydb1#password"},
		{"my_store-2://a/b", "my_store-2", "a/b"},
		{"myVault://a ", "myVault", "a "}, // trailing whitespace is kept, not trimmed
	}
	for _, tt := range tests {
		s, r, err := Split(tt.in)
		if err != nil || s != tt.store || r != tt.rest {
			t.Errorf("Split(%q) = %q, %q, %v", tt.in, s, r, err)
		}
	}
}

func TestSplitInvalid(t *testing.T) {
	for _, in := range []string{"://a", "my.store://a", "my store://a", " myVault://a", "plain"} {
		_, _, err := Split(in)
		if err == nil {
			t.Errorf("Split(%q) succeeded", in)
			continue
		}
		if in != "" && strings.Contains(err.Error(), in) {
			t.Errorf("error for %q contains the input: %v", in, err)
		}
	}
}

func TestCheckPath(t *testing.T) {
	valid := []string{"a", "db/mydb1", "work/clickhouse/analytics", "a b/c"}
	for _, p := range valid {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v", p, err)
		}
	}
	invalid := []string{"", "zz//yy", "/zz", "zz/", "zz/../yy", "zz/./yy", "..", "zz#yy"}
	for _, p := range invalid {
		err := CheckPath(p)
		if err == nil {
			t.Errorf("CheckPath(%q) succeeded", p)
			continue
		}
		if len(p) > 2 && strings.Contains(err.Error(), p) {
			t.Errorf("error for %q contains the input: %v", p, err)
		}
	}
}

func TestFields(t *testing.T) {
	p, f, ok := SplitField("db/mydb1#password")
	if p != "db/mydb1" || f != "password" || !ok {
		t.Errorf("SplitField = %q %q %v", p, f, ok)
	}
	if _, _, ok := SplitField("db/mydb1"); ok {
		t.Error("SplitField found a field where there is none")
	}
	if CheckField("password") != nil || CheckField("") == nil || CheckField("a#b") == nil {
		t.Error("CheckField rules are wrong")
	}
}

func TestShapes(t *testing.T) {
	if !IsReference("x://y") || IsReference("hunter2") {
		t.Error("IsReference")
	}
	if !LooksLikeRef("myVault://db") || LooksLikeRef("Abc def://x") || LooksLikeRef("hunter2") {
		t.Error("LooksLikeRef")
	}
	if !ValidName("my_db-1") || ValidName("my.db") || ValidName("") {
		t.Error("ValidName")
	}
}
