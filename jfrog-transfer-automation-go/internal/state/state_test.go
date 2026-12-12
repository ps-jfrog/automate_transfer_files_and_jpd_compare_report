package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCurrentRunRoundTripAndPythonCompatibleShape(t *testing.T) {
	dir := t.TempDir()
	if c, err := ReadCurrentRun(dir); c != nil || err != nil {
		t.Fatal("missing file should read as nil")
	}
	if err := WriteCurrentRun(dir, CurrentRun{Status: "running", RunDir: "/x/20260101_000000", StartedAt: 1767225600.5}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "current_run.json"))
	want := "{\n  \"status\": \"running\",\n  \"run_dir\": \"/x/20260101_000000\",\n  \"started_at\": 1767225600.5\n}"
	if string(b) != want {
		t.Fatalf("got:\n%s", b)
	}
	c, _ := ReadCurrentRun(dir)
	if c.Status != "running" || c.StartedAt != 1767225600.5 {
		t.Fatalf("%+v", c)
	}
	if StopRequested(dir) {
		t.Fatal("not stopped")
	}
	c.Status = "stopped"
	WriteCurrentRun(dir, *c)
	if !StopRequested(dir) {
		t.Fatal("stop should be detected")
	}
}

func TestReadsFilesWrittenByPython(t *testing.T) {
	dir := t.TempDir()
	py := `{
  "status": "completed",
  "ended_at": 1767225700.123,
  "run_dir": "/runs/20260101_000000"
}`
	os.WriteFile(filepath.Join(dir, "current_run.json"), []byte(py), 0o644)
	ts, ok := LastSuccessfulRunTime(dir)
	if !ok || ts.Unix() != 1767225700 {
		t.Fatalf("%v %v", ts, ok)
	}
}

func TestLastSuccessfulRunFallsBackToSummary(t *testing.T) {
	dir := t.TempDir()
	WriteCurrentRun(dir, CurrentRun{Status: "stopped"})
	for i, st := range []string{"partial", "completed"} {
		rd := filepath.Join(dir, "2026010"+string(rune('1'+i))+"_000000")
		os.MkdirAll(rd, 0o755)
		WriteSummary(rd, Summary{Status: st, EndedAt: float64(1767225600 + i*100), Repos: []string{"a"}})
	}
	ts, ok := LastSuccessfulRunTime(dir)
	if !ok || ts.Unix() != 1767225700 {
		t.Fatalf("%v %v", ts, ok)
	}
	if _, ok := LastSuccessfulRunTime(t.TempDir()); ok {
		t.Fatal("empty dir has no last run")
	}
}

func TestNextScheduledRunISOFormat(t *testing.T) {
	dir := t.TempDir()
	la, _ := time.LoadLocation("America/Los_Angeles")
	start := time.Date(2026, 1, 10, 1, 0, 0, 0, la)
	end := time.Date(2026, 1, 10, 5, 0, 0, 0, la)
	WriteNextScheduledRun(dir, start, &end)
	b, _ := os.ReadFile(filepath.Join(dir, "next_scheduled_run.json"))
	if !strings.Contains(string(b), `"next_run_start": "2026-01-10T01:00:00-08:00"`) ||
		!strings.Contains(string(b), `"next_run_end": "2026-01-10T05:00:00-08:00"`) {
		t.Fatalf("%s", b)
	}
	WriteNextScheduledRun(dir, start, nil)
	b, _ = os.ReadFile(filepath.Join(dir, "next_scheduled_run.json"))
	if !strings.Contains(string(b), `"next_run_end": null`) {
		t.Fatalf("%s", b)
	}
}
