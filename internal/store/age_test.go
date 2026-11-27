package store

import (
	"testing"
	"time"
)

func TestParseAge(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"1d", 24 * time.Hour},
		{"1 day", 24 * time.Hour},
		{"2w", 14 * 24 * time.Hour},
		{"12h", 12 * time.Hour},
		{"90m", 90 * time.Minute},
		{"1h30m", 90 * time.Minute},
		{"30s", 30 * time.Second},
		{" 1 week ", 7 * 24 * time.Hour},
	}
	for _, tc := range cases {
		got, err := ParseAge(tc.in)
		if err != nil {
			t.Fatalf("ParseAge(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseAge(%q)=%s want %s", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "0s", "nope", "-1h", "1"} {
		if _, err := ParseAge(bad); err == nil {
			t.Fatalf("ParseAge(%q) accepted", bad)
		}
	}
}
