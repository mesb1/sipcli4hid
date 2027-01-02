package main

// Call duration limit (-max-duration) and logging to a file (-log-file).

import (
	"errors"
	"flag"
	"io"
	"log"
	"math"
	"os"
	"strconv"
	"time"
)

var (
	maxDurFlag = flag.String("max-duration", "", "hang up this long after answer: 90, 10s, 20m, 30h, 1h30m (default: no limit)")
	logFile    = flag.String("log-file", "", "also append program messages to this file")

	maxDur time.Duration // 0 = no limit
)

// parseLimit reads a duration; a bare number means seconds.
func parseLimit(s string) (time.Duration, error) {
	bad := errors.New("invalid -max-duration, expected for example 90, 10s, 20m, 30h or 1h30m")
	if s == "" {
		return 0, nil
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 || n > math.MaxInt64/int64(time.Second) {
			return 0, bad
		}
		return time.Duration(n) * time.Second, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, bad
	}
	return d, nil
}

func setupLog(path string) error {
	if path == "" {
		return nil
	}
	// 0600: the log holds phone numbers and message texts
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	return nil
}

func checkLimit(now time.Time) {
	if answerFor > 0 && call != nil && call.auto && call.up && now.Sub(call.upAt) >= answerFor {
		log.Printf("auto-answered call: %s passed, hanging up", answerFor)
		hangup()
	}
	if maxDur > 0 && call != nil && call.up && now.Sub(call.upAt) >= maxDur {
		log.Printf("call duration limit %s reached", maxDur)
		hangup()
	}
}
