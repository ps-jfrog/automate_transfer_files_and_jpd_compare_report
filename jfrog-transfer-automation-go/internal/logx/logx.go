// Package logx is a tiny logger:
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

// Rotation defaults; change them with SetRotation (config: logging.max_size_mb, logging.backup_count).
const (
	defaultMaxBytes    = 10 * 1024 * 1024
	defaultBackupCount = 5
)

var (
	maxBytes    int64 = defaultMaxBytes
	backupCount       = defaultBackupCount

	mu           sync.Mutex
	file         *rotatingFile
	consoleLevel           = Warning // before Setup, only warnings and errors reach the console
	console      io.Writer = os.Stderr
)

// SetRotation sets when run.log rotates and how many rotated copies
// (run.log.1 .. run.log.N) are kept. maxSize <= 0 and backups < 0 select the
// defaults. Call it before Setup; it also applies to an already open log.
func SetRotation(maxSize int64, backups int) {
	mu.Lock()
	defer mu.Unlock()
	if maxSize <= 0 {
		maxSize = defaultMaxBytes
	}
	if backups < 0 {
		backups = defaultBackupCount
	}
	maxBytes, backupCount = maxSize, backups
}

// Setup (re)configures logging into dir/run.log, replacing any previous
// configuration.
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
// size-based rotation: run.log, run.log.1 .. run.log.N (default 10 MB, 5 backups; see
// docs/TROUBLESHOOTING.md)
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
	if backupCount == 0 { // keep no history: start the file over
		os.Remove(r.path)
		r.reopen()
		return
	}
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
	r.reopen()
}

func (r *rotatingFile) reopen() {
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
