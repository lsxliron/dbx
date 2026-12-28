// Package problem defines the config problem type shared by backend, store,
// and internal/config. It imports no other dbx package, so it can't cause an
// import cycle.
package problem

import "fmt"

// Severity of a problem.
type Severity int

const (
	Error   Severity = iota // rejects the config
	Warning                 // reported, doesn't reject the config
)

// Problem is one config error or warning.
type Problem struct {
	Severity Severity
	Where    string // dotted path, such as "db.mydb1.password"
	Msg      string
}

// Errorf builds an error-severity problem.
func Errorf(where, format string, args ...any) Problem {
	return Problem{Severity: Error, Where: where, Msg: fmt.Sprintf(format, args...)}
}

// Warnf builds a warning.
func Warnf(where, format string, args ...any) Problem {
	return Problem{Severity: Warning, Where: where, Msg: fmt.Sprintf(format, args...)}
}

// String formats the problem as "<path>: <where>: <msg>", with "warning: "
// before the message for warnings.
func (p Problem) String(path string) string {
	msg := p.Msg
	if p.Severity == Warning {
		msg = "warning: " + msg
	}
	if p.Where == "" {
		return path + ": " + msg
	}
	return path + ": " + p.Where + ": " + msg
}
