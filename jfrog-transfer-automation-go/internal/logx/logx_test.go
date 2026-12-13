package logx

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// reset returns logging to its zero state and captures console output.
func reset(t *testing.T) *bytes.Buffer {
	t.Helper()
	Close()
	var buf bytes.Buffer
	SetConsole(&buf)
	SetRotation(0, -1) // defaults
	consoleLevel = Warning
	t.Cleanup(func() {
		Close()
		SetConsole(os.Stderr)
		SetRotation(0, -1)
		consoleLevel = Warning
	})
	return &buf
}

// logDir returns a temp dir whose open run.log is closed before the dir is
// removed (Windows cannot delete open files). Cleanups run last-in-first-out,
// so Close is registered after TempDir.
func logDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Cleanup(Close)
	return dir
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLineFormat(t *testing.T) {
	reset(t)
	dir := t.TempDir()
	if err := Setup(dir, false); err != nil {
		t.Fatal(err)
	}
	Infof("hello %s %d", "world", 42)
	Warnf("careful")
	Close()

	lines := strings.Split(strings.TrimSpace(readFile(t, filepath.Join(dir, "run.log"))), "\n")
	if len(lines) != 2 {
		t.Fatalf("want 2 lines, got %q", lines)
	}
	re := regexp.MustCompile(`^\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2} (INFO|WARNING) .+$`)
	for _, l := range lines {
		if !re.MatchString(l) {
			t.Errorf("line %q does not match YYYY-MM-DD HH:MM:SS LEVEL message", l)
		}
	}
	if !strings.HasSuffix(lines[0], " INFO hello world 42") || !strings.HasSuffix(lines[1], " WARNING careful") {
		t.Errorf("unexpected messages: %q", lines)
	}
}

func TestLevelNames(t *testing.T) {
	for l, want := range map[Level]string{Debug: "DEBUG", Info: "INFO", Warning: "WARNING", Error: "ERROR"} {
		if l.String() != want {
			t.Errorf("Level(%d) = %q, want %q", l, l.String(), want)
		}
	}
}

func TestFileAlwaysGetsDebugConsoleIsFiltered(t *testing.T) {
	con := reset(t)
	dir := t.TempDir()
	if err := Setup(dir, false); err != nil { // non-verbose: console shows INFO and above
		t.Fatal(err)
	}
	Debugf("dbg-msg")
	Infof("info-msg")
	Errorf("err-msg")
	Close()

	file := readFile(t, filepath.Join(dir, "run.log"))
	for _, m := range []string{"dbg-msg", "info-msg", "err-msg"} {
		if !strings.Contains(file, m) {
			t.Errorf("run.log is missing %q", m)
		}
	}
	out := con.String()
	if strings.Contains(out, "dbg-msg") {
		t.Errorf("DEBUG must not reach the console without --verbose: %q", out)
	}
	if !strings.Contains(out, "INFO info-msg") || !strings.Contains(out, "ERROR err-msg") {
		t.Errorf("console should show INFO and ERROR lines: %q", out)
	}
}

func TestVerboseShowsDebugOnConsole(t *testing.T) {
	con := reset(t)
	if err := Setup(logDir(t), true); err != nil {
		t.Fatal(err)
	}
	Debugf("dbg-msg")
	if !strings.Contains(con.String(), "DEBUG dbg-msg") {
		t.Errorf("verbose console should show DEBUG: %q", con.String())
	}
}

func TestBeforeSetupOnlyWarningsAsPlainText(t *testing.T) {
	con := reset(t)
	Infof("quiet")
	Warnf("loud")
	if got := con.String(); got != "loud\n" {
		t.Errorf("before Setup want only the plain warning text, got %q", got)
	}
}

func TestSetupAppendsToExistingLog(t *testing.T) {
	reset(t)
	dir := t.TempDir()
	for _, m := range []string{"first", "second"} {
		if err := Setup(dir, false); err != nil {
			t.Fatal(err)
		}
		Infof("%s", m)
		Close()
	}
	got := readFile(t, filepath.Join(dir, "run.log"))
	if !strings.Contains(got, "first") || !strings.Contains(got, "second") {
		t.Errorf("run.log should keep earlier runs: %q", got)
	}
}

func TestDefaultRotationSettings(t *testing.T) {
	reset(t)
	if maxBytes != 10*1024*1024 || backupCount != 5 {
		t.Errorf("defaults = %d bytes, %d backups; want 10 MB, 5", maxBytes, backupCount)
	}
	SetRotation(20*1024*1024, 7)
	if maxBytes != 20*1024*1024 || backupCount != 7 {
		t.Errorf("SetRotation not applied: %d, %d", maxBytes, backupCount)
	}
	SetRotation(0, -1) // invalid values select the defaults
	if maxBytes != 10*1024*1024 || backupCount != 5 {
		t.Errorf("invalid values should select the defaults, got %d, %d", maxBytes, backupCount)
	}
}

// writeBatches logs n numbered batches of 20 lines of ~200 bytes each (~4 KB per batch).
func writeBatches(n int) {
	pad := strings.Repeat("x", 180)
	for b := 0; b < n; b++ {
		for i := 0; i < 20; i++ {
			Debugf("batch-%d %s", b, pad)
		}
	}
}

func TestRotationHonoursConfiguredSizeAndBackupCount(t *testing.T) {
	reset(t)
	dir := logDir(t)
	const limit = 8 * 1024
	SetRotation(limit, 2)
	if err := Setup(dir, false); err != nil {
		t.Fatal(err)
	}
	writeBatches(10) // ~40 KB: several rotations at an 8 KB limit
	Close()

	log := filepath.Join(dir, "run.log")
	for _, suffix := range []string{"", ".1", ".2"} {
		st, err := os.Stat(log + suffix)
		if err != nil {
			t.Fatalf("run.log%s should exist: %v", suffix, err)
		}
		if st.Size() > limit {
			t.Errorf("run.log%s is %d bytes, larger than the %d limit", suffix, st.Size(), limit)
		}
	}
	if _, err := os.Stat(log + ".3"); err == nil {
		t.Error("run.log.3 must not exist when backup_count is 2")
	}
	// Newest data is in run.log, older data in the higher-numbered backups.
	if !strings.Contains(readFile(t, log), "batch-9") {
		t.Error("run.log should contain the newest batch")
	}
	if strings.Contains(readFile(t, log+".2"), "batch-9") {
		t.Error("run.log.2 should hold older data than run.log")
	}
}

func TestRotationWithZeroBackupsKeepsNoHistory(t *testing.T) {
	reset(t)
	dir := logDir(t)
	SetRotation(4*1024, 0)
	if err := Setup(dir, false); err != nil {
		t.Fatal(err)
	}
	writeBatches(5)
	Close()

	log := filepath.Join(dir, "run.log")
	if _, err := os.Stat(log + ".1"); err == nil {
		t.Error("run.log.1 must not exist when backup_count is 0")
	}
	st, err := os.Stat(log)
	if err != nil || st.Size() > 4*1024 {
		t.Errorf("run.log should exist and stay within the limit: %v size=%v", err, st)
	}
	if !strings.Contains(readFile(t, log), "batch-4") {
		t.Error("run.log should contain the newest batch")
	}
}

func TestDefaultLimitRotatesAtTenMB(t *testing.T) {
	reset(t)
	dir := logDir(t)
	if err := Setup(dir, false); err != nil {
		t.Fatal(err)
	}
	chunk := strings.Repeat("x", 256*1024)
	for i := 0; i < 42; i++ { // ~10.5 MB: crosses the default 10 MB limit once
		Debugf("%s", chunk)
	}
	Close()
	if _, err := os.Stat(filepath.Join(dir, "run.log.1")); err != nil {
		t.Errorf("run.log.1 should exist after crossing 10 MB: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "run.log.2")); err == nil {
		t.Error("run.log.2 should not exist yet")
	}
}
