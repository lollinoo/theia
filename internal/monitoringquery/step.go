package monitoringquery

// This file implements server-side range step sizing and step parameter parsing
// to bound query_range cardinality to <= 2000 data points per series.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxMetricsRange is the maximum allowed range query window (366 days).
	MaxMetricsRange = 366 * 24 * time.Hour

	// DefaultMaxDataPoints is used when callers omit max_data_points.
	DefaultMaxDataPoints = 600
	// MinMaxDataPoints is the lower clamp for max_data_points.
	MinMaxDataPoints = 10
	// MaxMaxDataPoints is the upper clamp for max_data_points.
	MaxMaxDataPoints = 2000
)

// RangeStepLadder defines human-friendly query_range step intervals up to 24h.
// Intervals larger than 24h snap upward to whole days.
var RangeStepLadder = []time.Duration{
	1 * time.Second,
	5 * time.Second,
	10 * time.Second,
	15 * time.Second,
	30 * time.Second,
	1 * time.Minute,
	2 * time.Minute,
	5 * time.Minute,
	10 * time.Minute,
	15 * time.Minute,
	30 * time.Minute,
	1 * time.Hour,
	2 * time.Hour,
	6 * time.Hour,
	12 * time.Hour,
	24 * time.Hour,
}

// ComputeRangeStep computes a safe query_range step duration that guarantees
// floor(window/step)+1 <= clampedMaxDataPoints (<= 2000) points per series.
func ComputeRangeStep(start, end time.Time, requestedStep time.Duration, maxDataPoints int) (time.Duration, error) {
	if start.IsZero() || end.IsZero() || !start.Before(end) {
		return 0, fmt.Errorf("%w: start must be before end", ErrBadQuery)
	}
	window := end.Sub(start)
	if window > MaxMetricsRange {
		return 0, fmt.Errorf("%w: query range exceeds maximum window of 366 days", ErrBadQuery)
	}
	if requestedStep < 0 {
		return 0, fmt.Errorf("%w: step must be positive", ErrBadQuery)
	}

	if maxDataPoints <= 0 {
		maxDataPoints = DefaultMaxDataPoints
	} else if maxDataPoints < MinMaxDataPoints {
		maxDataPoints = MinMaxDataPoints
	} else if maxDataPoints > MaxMaxDataPoints {
		maxDataPoints = MaxMaxDataPoints
	}

	// Prometheus/VM query_range returns floor(window/step)+1 inclusive points,
	// so dividing by (maxDataPoints - 1) guarantees strictly <= maxDataPoints.
	denom := int64(maxDataPoints - 1)
	rawMin := time.Duration((int64(window) + denom - 1) / denom)

	snappedMin := snapStepUp(rawMin)
	if requestedStep > snappedMin {
		return requestedStep, nil
	}
	return snappedMin, nil
}

func snapStepUp(raw time.Duration) time.Duration {
	for _, candidate := range RangeStepLadder {
		if candidate >= raw {
			return candidate
		}
	}
	const day = 24 * time.Hour
	days := (int64(raw) + int64(day) - 1) / int64(day)
	if days < 1 {
		days = 1
	}
	return time.Duration(days) * day
}

// ParseStepParam parses an optional step string ("", "auto", numeric seconds like "15",
// Go durations like "30s"/"5m"/"1h", or day suffixes like "1d"/"7d").
func ParseStepParam(raw string) (time.Duration, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "auto" {
		return 0, nil
	}

	// Plain numeric seconds (e.g. "15", "60", "0.5").
	if secs, err := strconv.ParseFloat(s, 64); err == nil {
		if math.IsNaN(secs) || math.IsInf(secs, 0) || secs <= 0 {
			return 0, fmt.Errorf("%w: invalid step %q", ErrBadQuery, raw)
		}
		d := time.Duration(secs * float64(time.Second))
		if d <= 0 || secs > float64(MaxMetricsRange/time.Second) {
			return 0, fmt.Errorf("%w: step %q out of bounds", ErrBadQuery, raw)
		}
		return d, nil
	}

	// Day shorthand (e.g. "1d", "7d").
	if strings.HasSuffix(s, "d") {
		numStr := strings.TrimSuffix(s, "d")
		days, err := strconv.ParseFloat(numStr, 64)
		if err != nil || math.IsNaN(days) || math.IsInf(days, 0) || days <= 0 {
			return 0, fmt.Errorf("%w: invalid step %q", ErrBadQuery, raw)
		}
		if days > 366 {
			return 0, fmt.Errorf("%w: step %q out of bounds", ErrBadQuery, raw)
		}
		d := time.Duration(days * float64(24*time.Hour))
		if d <= 0 {
			return 0, fmt.Errorf("%w: invalid step %q", ErrBadQuery, raw)
		}
		return d, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%w: invalid step %q", ErrBadQuery, raw)
	}
	if d > MaxMetricsRange {
		return 0, fmt.Errorf("%w: step %q out of bounds", ErrBadQuery, raw)
	}
	return d, nil
}
