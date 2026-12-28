// Package exitcode defines dbx's exit codes and an error type that carries one.
//
// The codes apply only to failures before dbx replaces itself with the
// database client. After exec, the exit status is the client's own.
package exitcode

import "errors"

// Exit codes, in the sysexits range where one fits.
const (
	OK           = 0
	Internal     = 1 // a failure with no specific code; a bug
	Usage        = 64
	NotFound     = 65 // secret path, pass entry, or Vault field not found
	NoConfig     = 66
	UnknownAlias = 67
	Unavailable  = 69 // secret store unreachable
	ExecFailed   = 71
	NoBinary     = 72
	Auth         = 77
	Config       = 78
	Cancelled    = 130
)

// Error is an error with an exit code.
type Error struct {
	Code int
	Msg  string
	Err  error
}

// New returns an *Error. err may be nil.
func New(code int, msg string, err error) *Error {
	return &Error{Code: code, Msg: msg, Err: err}
}

func (e *Error) Error() string {
	switch {
	case e.Err == nil:
		return e.Msg
	case e.Msg == "":
		return e.Err.Error()
	default:
		return e.Msg + ": " + e.Err.Error()
	}
}

func (e *Error) Unwrap() error { return e.Err }

// CodeOf returns 0 for nil, the code of the first *Error in err's chain, or
// Internal when the chain holds no *Error.
func CodeOf(err error) int {
	if err == nil {
		return OK
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return Internal
}
