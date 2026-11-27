package store

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var agePattern = regexp.MustCompile(`^(\d+)\s*(s|secs?|seconds?|m|mins?|minutes?|h|hrs?|hours?|d|days?|w|weeks?)$`)

// ParseAge parses how long a stream has been idle.
// Go durations work (90s, 12h, 1h30m), and so do days and weeks (1d, 2w, "1 day").
func ParseAge(raw string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, fmt.Errorf("empty age")
	}
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return 0, fmt.Errorf("age must be positive")
		}
		return d, nil
	}
	m := agePattern.FindStringSubmatch(s)
	if m == nil {
		return 0, fmt.Errorf("invalid age %q (try 1d, 12h, 30m, 1w)", raw)
	}
	n, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("age must be positive")
	}
	unit := ageUnit(m[2])
	if n > int64((1<<63-1)/unit) {
		return 0, fmt.Errorf("age too large")
	}
	return time.Duration(n) * unit, nil
}

func ageUnit(unit string) time.Duration {
	switch {
	case strings.HasPrefix(unit, "s"):
		return time.Second
	case strings.HasPrefix(unit, "m"):
		return time.Minute
	case strings.HasPrefix(unit, "h"):
		return time.Hour
	case strings.HasPrefix(unit, "d"):
		return 24 * time.Hour
	default:
		return 7 * 24 * time.Hour
	}
}
