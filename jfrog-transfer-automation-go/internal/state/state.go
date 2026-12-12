// Package state reads and writes the small JSON files that coordinate runs
// (current_run.json, last_run_time.json, next_scheduled_run.json,
// summary.json). Key names and 2-space indentation match the Python tool so an
// output_dir can be shared between both implementations.
package state

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Now returns the current epoch seconds as a float, like Python's time.time().
func Now() float64 { return float64(time.Now().UnixNano()) / 1e9 }

// CurrentRun is current_run.json.
type CurrentRun struct {
	Status         string      `json:"status"`
	RunDir         string      `json:"run_dir,omitempty"`
	StartedAt      float64     `json:"started_at,omitempty"`
	ResumedAt      float64     `json:"resumed_at,omitempty"`
	EndedAt        float64     `json:"ended_at,omitempty"`
	StoppedAt      float64     `json:"stopped_at,omitempty"`
	ClearedAt      float64     `json:"cleared_at,omitempty"`
	PreviousStatus *CurrentRun `json:"previous_status,omitempty"`
}

func marshal(v any) ([]byte, error) { return json.MarshalIndent(v, "", "  ") }

// WriteCurrentRun writes current_run.json, creating runBase if needed.
func WriteCurrentRun(runBase string, c CurrentRun) error {
	if err := os.MkdirAll(runBase, 0o755); err != nil {
		return err
	}
	b, err := marshal(c)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(runBase, "current_run.json"), b, 0o644)
}

// ReadCurrentRun returns nil when the file does not exist.
func ReadCurrentRun(runBase string) (*CurrentRun, error) {
	b, err := os.ReadFile(filepath.Join(runBase, "current_run.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c CurrentRun
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// StopRequested is true when current_run.json says "stopped".
func StopRequested(runBase string) bool {
	c, err := ReadCurrentRun(runBase)
	return err == nil && c != nil && c.Status == "stopped"
}

// WriteLastRunTime writes last_run_time.json.
func WriteLastRunTime(runBase string, ts float64) error {
	b, _ := marshal(map[string]float64{"last_run_time": ts})
	return os.WriteFile(filepath.Join(runBase, "last_run_time.json"), b, 0o644)
}

// WriteNextScheduledRun writes next_scheduled_run.json (end may be nil).
func WriteNextScheduledRun(runBase string, start time.Time, end *time.Time) error {
	payload := struct {
		Start string  `json:"next_run_start"`
		End   *string `json:"next_run_end"`
	}{Start: isoformat(start)}
	if end != nil {
		s := isoformat(*end)
		payload.End = &s
	}
	b, _ := marshal(payload)
	return os.WriteFile(filepath.Join(runBase, "next_scheduled_run.json"), b, 0o644)
}

// isoformat renders like Python's datetime.isoformat() (offset as +HH:MM).
func isoformat(t time.Time) string { return t.Format("2006-01-02T15:04:05.999999-07:00") }

// Summary is the per-run summary.json.
type Summary struct {
	Status    string   `json:"status"`
	StartedAt float64  `json:"started_at"`
	EndedAt   float64  `json:"ended_at"`
	Repos     []string `json:"repos"`
	Message   string   `json:"message"`
}

// WriteSummary writes <runDir>/summary.json.
func WriteSummary(runDir string, s Summary) error {
	b, err := marshal(s)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(runDir, "summary.json"), b, 0o644)
}

// LastSuccessfulRunTime mirrors _get_last_successful_run_time: first
// current_run.json (completed + ended_at), then summary.json in the 10 most
// recent timestamped run directories. Returns ok=false when none is found.
func LastSuccessfulRunTime(runBase string) (time.Time, bool) {
	if c, _ := ReadCurrentRun(runBase); c != nil && c.Status == "completed" && c.EndedAt != 0 {
		return fromEpoch(c.EndedAt), true
	}
	entries, err := filepath.Glob(filepath.Join(runBase, "20*"))
	if err != nil {
		return time.Time{}, false
	}
	// newest first (names are sortable timestamps)
	for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
		entries[i], entries[j] = entries[j], entries[i]
	}
	if len(entries) > 10 {
		entries = entries[:10]
	}
	for _, dir := range entries {
		b, err := os.ReadFile(filepath.Join(dir, "summary.json"))
		if err != nil {
			continue
		}
		var s Summary
		if json.Unmarshal(b, &s) != nil {
			continue
		}
		if s.Status == "completed" && s.EndedAt != 0 {
			return fromEpoch(s.EndedAt), true
		}
	}
	return time.Time{}, false
}

func fromEpoch(f float64) time.Time {
	sec := int64(f)
	return time.Unix(sec, int64((f-float64(sec))*1e9)).UTC()
}

// FromEpoch converts an epoch-seconds float to a UTC time.
func FromEpoch(f float64) time.Time { return fromEpoch(f) }
