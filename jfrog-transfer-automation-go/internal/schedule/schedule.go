// Package schedule holds the daily-window time math used by the scheduler.
package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Window is one scheduled run window; End is nil when no end_time is set.
type Window struct {
	Start time.Time
	End   *time.Time
}

// ParseHHMM parses "HH:MM" like the Python parse_hhmm.
func ParseHHMM(v string) (hour, minute int, err error) {
	parts := strings.Split(v, ":")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("Invalid time format: %s", v)
	}
	hour, err = strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return 0, 0, fmt.Errorf("Invalid time format: %s", v)
	}
	minute, err = strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return 0, 0, fmt.Errorf("Invalid time format: %s", v)
	}
	if hour < 0 || hour > 23 || minute < 0 || minute > 59 {
		return 0, 0, fmt.Errorf("Invalid time format: %s", v)
	}
	return hour, minute, nil
}

// LoadZone loads an IANA zone (tzdata is embedded in the binary).
func LoadZone(name string) (*time.Location, error) {
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("unknown timezone %q: %w", name, err)
	}
	return loc, nil
}

// combine builds a wall-clock time in loc (datetime.combine(date, time, zone)).
func combine(y int, m time.Month, d, hh, mm int, loc *time.Location) time.Time {
	return time.Date(y, m, d, hh, mm, 0, 0, loc)
}

// NextWindow returns the next strictly-future window start (and its end).
func NextWindow(now time.Time, startHHMM, endHHMM, tz string) (Window, error) {
	loc, err := LoadZone(tz)
	if err != nil {
		return Window{}, err
	}
	sh, sm, err := ParseHHMM(startHHMM)
	if err != nil {
		return Window{}, err
	}
	local := now.In(loc)
	start := combine(local.Year(), local.Month(), local.Day(), sh, sm, loc)
	if !start.After(local) {
		start = start.AddDate(0, 0, 1)
	}
	w := Window{Start: start}
	if endHHMM != "" {
		eh, em, err := ParseHHMM(endHHMM)
		if err != nil {
			return Window{}, err
		}
		end := combine(start.Year(), start.Month(), start.Day(), eh, em, loc)
		if !end.After(start) {
			end = end.AddDate(0, 0, 1)
		}
		w.End = &end
	}
	return w, nil
}

// SleepSecondsUntil returns whole seconds until target (never negative).
func SleepSecondsUntil(target time.Time) int {
	d := int(time.Until(target).Seconds())
	if d < 0 {
		return 0
	}
	return d
}

// MissedWindows lists schedule windows strictly between lastRun and now.
func MissedWindows(lastRun, now time.Time, startHHMM, endHHMM, tz string) ([]Window, error) {
	loc, err := LoadZone(tz)
	if err != nil {
		return nil, err
	}
	sh, sm, err := ParseHHMM(startHHMM)
	if err != nil {
		return nil, err
	}
	localLast := lastRun.In(loc)
	localNow := now.In(loc)

	var missed []Window
	y, m, d := localLast.Date()
	cur := time.Date(y, m, d, 0, 0, 0, 0, loc)
	ny, nm, nd := localNow.Date()
	lastDay := time.Date(ny, nm, nd, 0, 0, 0, 0, loc)
	for !cur.After(lastDay) {
		ws := combine(cur.Year(), cur.Month(), cur.Day(), sh, sm, loc)
		if ws.After(localLast) && ws.Before(localNow) {
			w := Window{Start: ws}
			if endHHMM != "" {
				eh, em, err := ParseHHMM(endHHMM)
				if err != nil {
					return nil, err
				}
				we := combine(cur.Year(), cur.Month(), cur.Day(), eh, em, loc)
				if !we.After(ws) {
					we = we.AddDate(0, 0, 1)
				}
				w.End = &we
			}
			missed = append(missed, w)
		}
		cur = cur.AddDate(0, 0, 1)
	}
	return missed, nil
}

// EndTimestamp returns today's end_time (or tomorrow's if already past) as
// epoch seconds; ok=false when end is empty.
func EndTimestamp(endHHMM, tz string, now time.Time) (float64, bool, error) {
	if endHHMM == "" {
		return 0, false, nil
	}
	loc, err := LoadZone(tz)
	if err != nil {
		return 0, false, err
	}
	eh, em, err := ParseHHMM(endHHMM)
	if err != nil {
		return 0, false, err
	}
	local := now.In(loc)
	end := combine(local.Year(), local.Month(), local.Day(), eh, em, loc)
	if !end.After(local) {
		end = end.AddDate(0, 0, 1)
	}
	return float64(end.UnixNano()) / 1e9, true, nil
}
