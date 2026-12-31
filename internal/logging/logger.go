package logging

// This file defines logger logging setup behavior.

import (
	"fmt"
	"log"
	"strings"
	"sync/atomic"
	"time"
)

// Level represents level data used by the package.
type Level int32

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

// Entry describes a structured log event forwarded to an optional Sink.
type Entry struct {
	Timestamp time.Time
	Level     Level
	LevelName string
	Message   string
}

// Sink receives emitted log entries asynchronously or non-blockingly.
type Sink func(Entry)

var (
	currentLevel atomic.Int32
	logSink      atomic.Pointer[Sink]
)

// SetSink installs an optional sink invoked after each enabled log message.
// Passing nil clears any installed sink.
func SetSink(s Sink) {
	if s == nil {
		logSink.Store(nil)
		return
	}
	logSink.Store(&s)
}

// ClearSink removes any installed log sink.
func ClearSink() {
	logSink.Store(nil)
}

func init() {
	currentLevel.Store(int32(LevelInfo))
}

func Configure(raw string) Level {
	level := ParseLevel(raw)
	currentLevel.Store(int32(level))
	if level == LevelDebug {
		log.SetFlags(log.LstdFlags | log.Lmicroseconds | log.Lshortfile)
	} else {
		log.SetFlags(log.LstdFlags)
	}
	return level
}

// ParseLevel parses level input for the package.
func ParseLevel(raw string) Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return LevelDebug
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	case "info", "":
		return LevelInfo
	default:
		return LevelInfo
	}
}

func Enabled(level Level) bool {
	return level >= Level(currentLevel.Load())
}

func levelName(level Level) string {
	switch level {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warning"
	case LevelError:
		return "error"
	default:
		return "info"
	}
}

func logf(level Level, prefix string, format string, args ...any) {
	if !Enabled(level) {
		return
	}
	msg := fmt.Sprintf(format, args...)
	_ = log.Output(3, prefix+" "+msg)
	if sink := logSink.Load(); sink != nil {
		(*sink)(Entry{
			Timestamp: time.Now().UTC(),
			Level:     level,
			LevelName: levelName(level),
			Message:   msg,
		})
	}
}

func Debugf(format string, args ...any) {
	logf(LevelDebug, "DEBUG", format, args...)
}

func Infof(format string, args ...any) {
	logf(LevelInfo, "INFO", format, args...)
}

func Warnf(format string, args ...any) {
	logf(LevelWarn, "WARN", format, args...)
}

func Errorf(format string, args ...any) {
	logf(LevelError, "ERROR", format, args...)
}
