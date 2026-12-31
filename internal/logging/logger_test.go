package logging

// This file exercises logger behavior so refactors preserve the documented contract.

import (
	"bytes"
	"log"
	"strings"
	"testing"
)

func restoreLogger(t *testing.T) {
	t.Helper()

	originalWriter := log.Writer()
	originalFlags := log.Flags()
	t.Cleanup(func() {
		ClearSink()
		Configure("info")
		log.SetOutput(originalWriter)
		log.SetFlags(originalFlags)
	})
}

func TestConfigureNormalizesKnownLevels(t *testing.T) {
	restoreLogger(t)

	cases := map[string]Level{
		"debug": LevelDebug,
		"info":  LevelInfo,
		"warn":  LevelWarn,
		"error": LevelError,
		"":      LevelInfo,
		"nope":  LevelInfo,
	}

	for raw, want := range cases {
		if got := Configure(raw); got != want {
			t.Fatalf("Configure(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestLoggerFiltersBelowConfiguredLevel(t *testing.T) {
	var buf bytes.Buffer
	restoreLogger(t)

	log.SetOutput(&buf)
	log.SetFlags(0)

	Configure("warn")
	Debugf("hidden debug")
	Infof("hidden info")
	Errorf("visible error")

	output := buf.String()
	if strings.Contains(output, "hidden") {
		t.Fatalf("output contains filtered message: %q", output)
	}
	if !strings.Contains(output, "ERROR visible error") {
		t.Fatalf("output missing error message: %q", output)
	}
}

func TestDebugShortFileReportsHelperCaller(t *testing.T) {
	var buf bytes.Buffer
	restoreLogger(t)

	log.SetOutput(&buf)
	Configure("debug")

	Debugf("caller check")

	output := buf.String()
	if !strings.Contains(output, "logger_test.go:") {
		t.Fatalf("output missing caller file: %q", output)
	}
	if strings.Contains(output, "logger.go:") {
		t.Fatalf("output points at logging helper instead of caller: %q", output)
	}
}

func TestWarnfOutputsAndPreservesCallerDepth(t *testing.T) {
	var buf bytes.Buffer
	restoreLogger(t)

	log.SetOutput(&buf)
	Configure("debug")

	Warnf("disk %s", "full")

	output := buf.String()
	if !strings.Contains(output, "WARN disk full") {
		t.Fatalf("output missing warn message: %q", output)
	}
	if !strings.Contains(output, "logger_test.go:") {
		t.Fatalf("output missing caller file: %q", output)
	}
	if strings.Contains(output, "logger.go:") {
		t.Fatalf("output points at logging helper instead of caller: %q", output)
	}
}

func TestSetSinkAndClearSinkAndLevelMapping(t *testing.T) {
	var buf bytes.Buffer
	restoreLogger(t)

	log.SetOutput(&buf)
	Configure("debug")

	var captured []Entry
	SetSink(func(e Entry) {
		captured = append(captured, e)
	})

	Debugf("d-%d", 1)
	Infof("i-%d", 2)
	Warnf("w-%d", 3)
	Errorf("e-%d", 4)

	if len(captured) != 4 {
		t.Fatalf("captured %d entries, want 4", len(captured))
	}

	want := []struct {
		level Level
		name  string
		msg   string
	}{
		{LevelDebug, "debug", "d-1"},
		{LevelInfo, "info", "i-2"},
		{LevelWarn, "warning", "w-3"},
		{LevelError, "error", "e-4"},
	}
	for i, w := range want {
		got := captured[i]
		if got.Level != w.level || got.LevelName != w.name || got.Message != w.msg {
			t.Fatalf("entry[%d] = {%v, %q, %q}, want {%v, %q, %q}", i, got.Level, got.LevelName, got.Message, w.level, w.name, w.msg)
		}
		if got.Timestamp.IsZero() {
			t.Fatalf("entry[%d] has zero timestamp", i)
		}
	}

	ClearSink()
	Infof("after clear")
	if len(captured) != 4 {
		t.Fatalf("ClearSink did not stop sink delivery: got %d entries, want 4", len(captured))
	}

	SetSink(func(e Entry) {
		captured = append(captured, e)
	})
	SetSink(nil)
	Errorf("after nil sink")
	if len(captured) != 4 {
		t.Fatalf("SetSink(nil) did not clear sink: got %d entries, want 4", len(captured))
	}
}
