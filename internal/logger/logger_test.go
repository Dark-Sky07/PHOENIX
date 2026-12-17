package logger

import (
	"testing"

	"github.com/op/go-logging"
)

func TestGetLogsHonorsExactPositiveLimit(t *testing.T) {
	logBufferMu.Lock()
	previous := logBuffer
	logBuffer = []struct {
		time  string
		level logging.Level
		log   string
	}{
		{time: "first", level: logging.DEBUG, log: "one"},
		{time: "second", level: logging.DEBUG, log: "two"},
	}
	logBufferMu.Unlock()
	t.Cleanup(func() {
		logBufferMu.Lock()
		logBuffer = previous
		logBufferMu.Unlock()
	})

	if got := GetLogs(1, "DEBUG"); len(got) != 1 {
		t.Fatalf("GetLogs(1) returned %d records, want exactly 1: %#v", len(got), got)
	}
	if got := GetLogs(0, "DEBUG"); len(got) != 0 {
		t.Fatalf("GetLogs(0) returned %#v, want no records", got)
	}
	if got := GetLogs(1, "not-a-level"); len(got) != 0 {
		t.Fatalf("GetLogs with invalid level returned %#v, want no records", got)
	}
}
