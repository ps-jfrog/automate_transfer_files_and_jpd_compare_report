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
	consoleLevel = Warning
	t.Cleanup(func() {
		Close()
		SetConsole(os.Stderr)
		consoleLevel = Warning
	})
	return &buf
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
	if err := Setup(t.TempDir(), true); err != nil {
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

func TestRotationKeepsThreeBackups(t *testing.T) {
	reset(t)
	dir := t.TempDir()
	if err := Setup(dir, false); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "run.log")
	chunk := strings.Repeat("x", 256*1024) // 256 KB per line
	// Write ~26 MB in numbered batches: enough for five rotations at 5 MB.
	for batch := 0; batch < 6; batch++ {
		for i := 0; i < 17; i++ {
			Debugf("batch-%d %s", batch, chunk)
		}
	}
	Close()

	for _, suffix := range []string{"", ".1", ".2", ".3"} {
		st, err := os.Stat(log + suffix)
		if err != nil {
			t.Fatalf("run.log%s should exist: %v", suffix, err)
		}
		if st.Size() > maxBytes {
			t.Errorf("run.log%s is %d bytes, larger than the %d limit", suffix, st.Size(), maxBytes)
		}
	}
	if _, err := os.Stat(log + ".4"); err == nil {
		t.Error("run.log.4 must not exist: only 3 backups are kept")
	}
	// Newest data is in run.log, older data in the higher-numbered backups.
	if !strings.Contains(readFile(t, log), "batch-5") {
		t.Error("run.log should contain the newest batch")
	}
	if strings.Contains(readFile(t, log+".3"), "batch-5") {
		t.Error("run.log.3 should hold older data than run.log")
	}
}
