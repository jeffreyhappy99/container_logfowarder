package main

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

type LogEntry struct {
	Timestamp time.Time
	Level     string
	Message   string
	Raw       string
}

var apacheStyleLogPattern = regexp.MustCompile(`^\[(.+?)\]\s+\[(.+?)\]\s+(.*)$`)

func NewLogEntry(raw string) LogEntry {
	entry := LogEntry{
		Timestamp: time.Now(),
		Level:     "info",
		Message:   raw,
		Raw:       raw,
	}

	timestamp, level, message, err := parseApacheStyleLog(raw)
	if err != nil {
		return entry
	}

	entry.Timestamp = timestamp
	entry.Level = normalizeLogLevel(level)
	entry.Message = message

	return entry
}

func parseApacheStyleLog(raw string) (time.Time, string, string, error) {
	matches := apacheStyleLogPattern.FindStringSubmatch(raw)
	if len(matches) != 4 {
		return time.Time{}, "", "", fmt.Errorf("invalid apache style log")
	}

	timestamp, err := time.Parse("Mon Jan 02 15:04:05 2006", matches[1])
	if err != nil {
		return time.Time{}, "", "", err
	}

	return timestamp, matches[2], matches[3], nil
}

func normalizeLogLevel(level string) string {
	level = strings.ToLower(strings.TrimSpace(level))

	switch level {
	case "emerg", "alert", "crit", "critical", "fatal":
		return "fatal"
	case "err", "error":
		return "error"
	case "warn", "warning":
		return "warn"
	case "notice":
		return "notice"
	case "info":
		return "info"
	case "debug":
		return "debug"
	default:
		return "info"
	}
}
