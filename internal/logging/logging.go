// Package logging sets up dbx's messages and its application log file.
//
// Everything dbx prints to stdout and stderr goes through the writers here,
// which copy each complete line to the log file with a timestamp and the
// stream name. The picker (drawn on /dev/tty) and the database client's own
// output after exec are not copied.
package logging

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// Logger owns the stdout and stderr writers, the logrus logger and the file.
type Logger struct {
	*logrus.Logger

	mu      sync.Mutex
	path    string   // the log file; opened on the first copied line
	file    *os.File // nil until opened
	closed  bool     // Close was called; copies are dropped until Reopen
	failed  bool     // the file couldn't be opened or written; warned once
	realErr io.Writer
	out     *lineWriter
	err     *lineWriter
	now     func() time.Time
}

// DefaultPath returns $XDG_STATE_HOME/dbx.log, else <home>/.local/state/dbx.log.
func DefaultPath(env func(string) (string, bool), home string) string {
	if dir, ok := env("XDG_STATE_HOME"); ok && dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "dbx.log")
	}
	return filepath.Join(home, ".local", "state", "dbx.log")
}

// NewDefault returns a Logger at level info that logs to the default file.
// It is used before the config is loaded.
func NewDefault(stdout, stderr io.Writer, env func(string) (string, bool), home string) *Logger {
	l := &Logger{
		path:    DefaultPath(env, home),
		realErr: stderr,
		now:     time.Now,
	}
	l.out = &lineWriter{l: l, stream: "stdout", real: stdout}
	l.err = &lineWriter{l: l, stream: "stderr", real: stderr}
	l.Logger = logrus.New()
	l.Logger.Out = l.err
	l.Logger.Formatter = &formatter{}
	l.Logger.Level = logrus.InfoLevel
	return l
}

// Configure applies the [log] table: level (debug when verbose) and file.
func (l *Logger) Configure(level, file string, verbose bool) {
	lv, err := logrus.ParseLevel(level)
	if err != nil {
		lv = logrus.InfoLevel
	}
	if verbose {
		lv = logrus.DebugLevel
	}
	l.Logger.SetLevel(lv)
	if file != "" {
		l.mu.Lock()
		if file != l.path {
			if l.file != nil {
				_ = l.file.Close()
				l.file = nil
			}
			l.path = file
			l.failed = false
		}
		l.mu.Unlock()
	}
}

// Path returns the log file path.
func (l *Logger) Path() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.path
}

// Stdout returns the writer for command output.
func (l *Logger) Stdout() io.Writer { return l.out }

// Stderr returns the writer for messages.
func (l *Logger) Stderr() io.Writer { return l.err }

// Close flushes partial lines and closes the file. It runs before exec.
func (l *Logger) Close() {
	l.out.flush()
	l.err.flush()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	l.closed = true
}

// Reopen undoes Close, after a failed exec. The file is opened again on the
// next copied line.
func (l *Logger) Reopen() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = false
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// StripANSI removes terminal escape sequences.
func StripANSI(s string) string { return ansiRE.ReplaceAllString(s, "") }

// copyLine appends one line to the file. Failures warn once on the real
// stderr and disable the file.
func (l *Logger) copyLine(stream, line string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || l.failed {
		return
	}
	if l.file == nil {
		if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
			l.fail(err)
			return
		}
		f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			l.fail(err)
			return
		}
		l.file = f
	}
	text := fmt.Sprintf("%s %s %s\n", l.now().Format(time.RFC3339), stream, StripANSI(line))
	if _, err := l.file.WriteString(text); err != nil {
		l.fail(err)
	}
}

func (l *Logger) fail(err error) {
	l.failed = true
	if l.file != nil {
		_ = l.file.Close()
		l.file = nil
	}
	if pe, ok := err.(*os.PathError); ok {
		err = pe.Err
	}
	fmt.Fprintf(l.realErr, "dbx: warning: can't write the log file %s: %v; continuing without it\n", l.path, err)
}

// lineWriter writes through to the real stream and copies complete lines.
type lineWriter struct {
	l      *Logger
	stream string
	real   io.Writer
	mu     sync.Mutex
	buf    []byte
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n, err := w.real.Write(p)
	w.mu.Lock()
	w.buf = append(w.buf, p...)
	var lines []string
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		lines = append(lines, strings.TrimSuffix(string(w.buf[:i]), "\r"))
		w.buf = w.buf[i+1:]
	}
	w.mu.Unlock()
	for _, line := range lines {
		w.l.copyLine(w.stream, line)
	}
	return n, err
}

func (w *lineWriter) flush() {
	w.mu.Lock()
	rest := string(w.buf)
	w.buf = nil
	w.mu.Unlock()
	if rest != "" {
		w.l.copyLine(w.stream, rest)
	}
}

// formatter prints "dbx: <message>", "dbx: warning: <message>" for warnings,
// and key=value fields at debug level.
type formatter struct{}

func (f *formatter) Format(e *logrus.Entry) ([]byte, error) {
	var b strings.Builder
	b.WriteString("dbx: ")
	if e.Level == logrus.WarnLevel {
		b.WriteString("warning: ")
	}
	b.WriteString(e.Message)
	if e.Logger != nil && e.Logger.IsLevelEnabled(logrus.DebugLevel) && len(e.Data) > 0 {
		keys := make([]string, 0, len(e.Data))
		for k := range e.Data {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, " %s=%v", k, e.Data[k])
		}
	}
	b.WriteByte('\n')
	return []byte(b.String()), nil
}
