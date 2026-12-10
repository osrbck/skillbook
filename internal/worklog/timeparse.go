package worklog

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Time ranges and timestamps. Every result is in the local time zone.

var (
	relative   = regexp.MustCompile(`^(\d+)\s*(min|m|h|d|w)$`)
	plainDate  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	allDigits  = regexp.MustCompile(`^\d+$`)
	clockZones = []string{"Z07:00", "Z0700", "Z07", ""}
)

func startOfDay(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

// parsePoint reads one point in time: now, today, yesterday, a date, a date and time, or a
// duration back from now (90m, 24h, 7d, 2w). As the end of a range a bare date means the end
// of that day.
func parsePoint(value string, end bool) (time.Time, error) {
	v := strings.ToLower(strings.TrimSpace(value))
	now := time.Now()
	day := 0
	if end {
		day = 1
	}
	switch v {
	case "now":
		return now, nil
	case "today":
		return startOfDay(now).AddDate(0, 0, day), nil
	case "yesterday":
		return startOfDay(now).AddDate(0, 0, day-1), nil
	}
	if m := relative.FindStringSubmatch(v); m != nil {
		amount, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"m": time.Minute, "min": time.Minute, "h": time.Hour,
			"d": 24 * time.Hour, "w": 7 * 24 * time.Hour}[m[2]]
		return now.Add(-time.Duration(amount) * unit), nil
	}
	if plainDate.MatchString(v) {
		d, err := time.ParseInLocation("2006-01-02", v, time.Local)
		if err != nil {
			return time.Time{}, fmt.Errorf("unrecognized time: %q", value)
		}
		return d.AddDate(0, 0, day), nil
	}
	if d, ok := toTime(value); ok {
		return d, nil
	}
	return time.Time{}, fmt.Errorf("unrecognized time: %q", value)
}

// parseRange turns a named range (today, last-week, 7d, A..B) or an explicit since/until into
// a start and an end; the end is exclusive.
func parseRange(spec, since, until string) (time.Time, time.Time, error) {
	now := time.Now()
	today := startOfDay(now)
	if spec != "" {
		s := strings.ToLower(strings.TrimSpace(spec))
		monday := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
		first := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, today.Location())
		switch s {
		case "today":
			return today, now, nil
		case "yesterday":
			return today.AddDate(0, 0, -1), today, nil
		case "this-week":
			return monday, now, nil
		case "last-week":
			return monday.AddDate(0, 0, -7), monday, nil
		case "this-month":
			return first, now, nil
		case "last-month":
			return first.AddDate(0, -1, 0), first, nil
		}
		if a, b, ok := strings.Cut(s, ".."); ok {
			start, err := parsePoint(a, false)
			if err != nil {
				return start, start, err
			}
			stop, err := parsePoint(b, true)
			return start, stop, err
		}
		start, err := parsePoint(s, false)
		if plainDate.MatchString(s) {
			return start, start.AddDate(0, 0, 1), err // a date is that day
		}
		return start, now, err // 7d, 24h: the last N
	}
	start, stop := today, now
	var err error
	if since != "" {
		if start, err = parsePoint(since, false); err != nil {
			return start, stop, err
		}
	}
	if until != "" {
		if stop, err = parsePoint(until, true); err != nil {
			return start, stop, err
		}
	}
	if !stop.After(start) {
		return start, stop, fmt.Errorf("range end must be after range start")
	}
	return start, stop, nil
}

// toTime reads a timestamp as the tools write them: ISO text, or seconds or milliseconds since
// 1970 as a number or as digits. A time without a zone is taken as UTC.
func toTime(value any) (time.Time, bool) {
	switch v := value.(type) {
	case float64:
		return fromEpoch(v)
	case int64:
		return fromEpoch(float64(v))
	case int:
		return fromEpoch(float64(v))
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return time.Time{}, false
		}
		if allDigits.MatchString(s) {
			n, err := strconv.ParseFloat(s, 64)
			if err != nil {
				return time.Time{}, false
			}
			return fromEpoch(n)
		}
		return fromISO(s)
	}
	return time.Time{}, false
}

func fromEpoch(ts float64) (time.Time, bool) {
	if ts > 1e11 { // milliseconds
		ts /= 1000
	}
	if ts < -6e10 || ts > 2e11 {
		return time.Time{}, false
	}
	sec := int64(ts)
	return time.Unix(sec, int64((ts-float64(sec))*1e9)).Local(), true
}

func fromISO(s string) (time.Time, bool) {
	if len(s) < 10 {
		return time.Time{}, false
	}
	if len(s) == 10 {
		d, err := time.Parse("2006-01-02", s)
		return d.Local(), err == nil
	}
	s = s[:10] + "T" + s[11:] // any separator between the date and the time
	for _, clock := range []string{"15:04:05", "15:04"} {
		for _, zone := range clockZones {
			if d, err := time.Parse("2006-01-02T"+clock+zone, s); err == nil {
				return d.Local(), true
			}
		}
	}
	return time.Time{}, false
}

func inRange(t time.Time, ok bool, start, end time.Time) bool {
	return ok && !t.Before(start) && t.Before(end)
}

// minute writes a time to the minute with its offset, 2026-11-03T09:00+03:00.
func minute(t time.Time) string { return t.Format("2006-01-02T15:04-07:00") }
