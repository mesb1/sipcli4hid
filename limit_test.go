package main

import (
	"testing"
	"time"
)

func TestParseLimit(t *testing.T) {
	for s, want := range map[string]time.Duration{"": 0, "90": 90 * time.Second, "10s": 10 * time.Second,
		"20m": 20 * time.Minute, "30h": 30 * time.Hour, "1h30m": 90 * time.Minute} {
		if got, err := parseLimit(s); err != nil || got != want {
			t.Fatal(s, got, err)
		}
	}
	for _, s := range []string{"-1", "-5m", "10x", "m", "99999999999999999"} {
		if _, err := parseLimit(s); err == nil {
			t.Fatal(s)
		}
	}
}
