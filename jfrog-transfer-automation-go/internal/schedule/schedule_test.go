package schedule

import (
	"testing"
	"time"
)

func mustLoc(t *testing.T, n string) *time.Location {
	t.Helper()
	l, err := time.LoadLocation(n)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNextWindowSameDayAndRollover(t *testing.T) {
	la := mustLoc(t, "America/Los_Angeles")
	now := time.Date(2026, 1, 10, 0, 30, 0, 0, la)
	w, err := NextWindow(now, "01:00", "05:00", "America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	if !w.Start.Equal(time.Date(2026, 1, 10, 1, 0, 0, 0, la)) {
		t.Fatalf("start %v", w.Start)
	}
	if !w.End.Equal(time.Date(2026, 1, 10, 5, 0, 0, 0, la)) {
		t.Fatalf("end %v", w.End)
	}
	// exactly at start -> strictly future => tomorrow
	w, _ = NextWindow(time.Date(2026, 1, 10, 1, 0, 0, 0, la), "01:00", "", "America/Los_Angeles")
	if !w.Start.Equal(time.Date(2026, 1, 11, 1, 0, 0, 0, la)) || w.End != nil {
		t.Fatalf("%v %v", w.Start, w.End)
	}
}

func TestEndRollsToNextDayWhenBeforeStart(t *testing.T) {
	la := mustLoc(t, "America/Los_Angeles")
	w, _ := NextWindow(time.Date(2026, 1, 10, 12, 0, 0, 0, la), "22:00", "02:00", "America/Los_Angeles")
	if !w.End.Equal(time.Date(2026, 1, 11, 2, 0, 0, 0, la)) {
		t.Fatalf("end %v", w.End)
	}
}

func TestDSTSpringForward(t *testing.T) {
	// 2026-03-08 02:00 does not exist in Los Angeles; a 02:30 window must still produce a valid instant.
	la := mustLoc(t, "America/Los_Angeles")
	now := time.Date(2026, 3, 7, 23, 0, 0, 0, la)
	w, err := NextWindow(now, "02:30", "", "America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	if !w.Start.After(now) || w.Start.Sub(now) > 6*time.Hour {
		t.Fatalf("unexpected start %v", w.Start)
	}
	// Next day's window keeps wall-clock time, not a 24h offset.
	w2, _ := NextWindow(time.Date(2026, 3, 8, 12, 0, 0, 0, la), "01:00", "", "America/Los_Angeles")
	if w2.Start.Hour() != 1 || w2.Start.Day() != 9 {
		t.Fatalf("got %v", w2.Start)
	}
}

func TestDSTFallBackWindowKeepsWallClock(t *testing.T) {
	la := mustLoc(t, "America/Los_Angeles")
	w, _ := NextWindow(time.Date(2026, 11, 1, 12, 0, 0, 0, la), "01:00", "", "America/Los_Angeles")
	if w.Start.Hour() != 1 || w.Start.Day() != 2 {
		t.Fatalf("got %v", w.Start)
	}
}

func TestMissedWindows(t *testing.T) {
	utc := time.UTC
	last := time.Date(2026, 1, 1, 6, 0, 0, 0, utc)
	now := time.Date(2026, 1, 4, 2, 0, 0, 0, utc)
	ws, err := MissedWindows(last, now, "01:00", "05:00", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	// Jan 2 01:00, Jan 3 01:00, Jan 4 01:00 (< now 02:00)
	if len(ws) != 3 {
		t.Fatalf("got %d: %v", len(ws), ws)
	}
	if ws[0].End == nil || ws[0].End.Hour() != 5 {
		t.Fatalf("end %v", ws[0].End)
	}
	// nothing missed when last run is recent
	ws, _ = MissedWindows(time.Date(2026, 1, 4, 1, 30, 0, 0, utc), now, "01:00", "", "UTC")
	if len(ws) != 0 {
		t.Fatalf("expected none, got %v", ws)
	}
}

func TestParseHHMM(t *testing.T) {
	if h, m, err := ParseHHMM("07:05"); err != nil || h != 7 || m != 5 {
		t.Fatal(h, m, err)
	}
	for _, bad := range []string{"7", "ab:cd", "25:00", "1:2:3", ""} {
		if _, _, err := ParseHHMM(bad); err == nil {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestEndTimestamp(t *testing.T) {
	utc := time.UTC
	now := time.Date(2026, 1, 10, 6, 0, 0, 0, utc)
	ts, ok, err := EndTimestamp("05:00", "UTC", now)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	want := float64(time.Date(2026, 1, 11, 5, 0, 0, 0, utc).Unix())
	if ts != want {
		t.Fatalf("got %v want %v", ts, want)
	}
	if _, ok, _ := EndTimestamp("", "UTC", now); ok {
		t.Fatal("empty end should be unset")
	}
}
