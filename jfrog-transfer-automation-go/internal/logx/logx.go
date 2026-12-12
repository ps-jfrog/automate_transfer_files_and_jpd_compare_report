// Package logx is a tiny logger that mirrors the Python tool's logging setup:
// a DEBUG-level rotating run.log plus a console handler (INFO, or DEBUG with
// --verbose), using the format "YYYY-MM-DD HH:MM:SS LEVEL message".
package logx

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Level is a log severity.
type Level int

const (
	Debug Level = iota
	Info
	Warning
	Error
)

func (l Level) String() string {
	switch l {
	case Debug:
		return "DEBUG"
	case Info:
		return "INFO"
	case Warning:
		return "WARNING"
	default:
		return "ERROR"
	}
}

const (
	maxBytes    = 5 * 1024 * 1024
	backupCount = 3
)

var (
	mu           sync.Mutex
	file         *rotatingFile
	consoleLevel           = Warning // before Setup, behave like Python's lastResort handler
	console      io.Writer = os.Stderr
)

// Setup (re)configures logging into dir/run.log, replacing any previous
// configuration (like Python's logger.handlers.clear()).
func Setup(dir string, verbose bool) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	rf, err := openRotating(filepath.Join(dir, "run.log"))
	if err != nil {
		return err
	}
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		file.close()
	}
	file = rf
	if verbose {
		consoleLevel = Debug
	} else {
		consoleLevel = Info
	}
	return nil
}

// SetConsole replaces the console writer (used by tests).
func SetConsole(w io.Writer) {
	mu.Lock()
	console = w
	mu.Unlock()
}

// Close flushes and closes the file handler.
func Close() {
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		file.close()
		file = nil
	}
}

func logf(l Level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	line := fmt.Sprintf("%s %s %s\n", time.Now().Format("2006-01-02 15:04:05"), l.String(), msg)
	mu.Lock()
	defer mu.Unlock()
	if file != nil {
		file.write(line)
	}
	if l >= consoleLevel {
		if file == nil {
			// No handler configured: plain message, like logging.lastResort.
			fmt.Fprintln(console, msg)
		} else {
			fmt.Fprint(console, line)
		}
	}
}

func Debugf(format string, args ...any) { logf(Debug, format, args...) }
func Infof(format string, args ...any)  { logf(Info, format, args...) }
func Warnf(format string, args ...any)  { logf(Warning, format, args...) }
func Errorf(format string, args ...any) { logf(Error, format, args...) }

// ---------------------------------------------------------------------------
// size-based rotation: run.log, run.log.1 .. run.log.3 (same naming as
// Python's RotatingFileHandler so the troubleshooting docs stay valid)
// ---------------------------------------------------------------------------

type rotatingFile struct {
	path string
	f    *os.File
	size int64
}

func openRotating(path string) (*rotatingFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	return &rotatingFile{path: path, f: f, size: st.Size()}, nil
}

func (r *rotatingFile) write(s string) {
	if r.f == nil {
		return
	}
	if r.size+int64(len(s)) >= maxBytes {
		r.rotate()
	}
	n, _ := r.f.WriteString(s)
	r.size += int64(n)
}

func (r *rotatingFile) rotate() {
	r.f.Close()
	for i := backupCount - 1; i >= 1; i-- {
		src := fmt.Sprintf("%s.%d", r.path, i)
		dst := fmt.Sprintf("%s.%d", r.path, i+1)
		if _, err := os.Stat(src); err == nil {
			os.Remove(dst)
			os.Rename(src, dst)
		}
	}
	os.Remove(r.path + ".1")
	os.Rename(r.path, r.path+".1")
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		r.f = nil
		return
	}
	r.f = f
	r.size = 0
}

func (r *rotatingFile) close() {
	if r.f != nil {
		r.f.Close()
		r.f = nil
	}
}
