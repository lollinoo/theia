package monitoringquery

import (
	"errors"
	"testing"
	"time"
)

func TestComputeRangeStep_MaxDataPointsClamping(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		window    time.Duration
		maxPoints int
		wantClamped int
		wantStep  time.Duration
	}{
		{
			name:        "zero defaults to 600",
			window:      599 * time.Second,
			maxPoints:   0,
			wantClamped: DefaultMaxDataPoints,
			wantStep:    1 * time.Second, // 599 / 599 = 1s -> 600 inclusive points
		},
		{
			name:        "negative defaults to 600",
			window:      600 * time.Second,
			maxPoints:   -42,
			wantClamped: DefaultMaxDataPoints,
			wantStep:    5 * time.Second, // ceil(600/599) > 1s -> snaps up to 5s
		},
		{
			name:        "below min 1 clamps to 10",
			window:      9 * time.Second,
			maxPoints:   1,
			wantClamped: MinMaxDataPoints,
			wantStep:    1 * time.Second, // 9 / (10-1) = 1s -> 10 inclusive points
		},
		{
			name:        "below min 9 clamps to 10 and uses denom 9",
			window:      10 * time.Second,
			maxPoints:   9,
			wantClamped: MinMaxDataPoints,
			wantStep:    5 * time.Second, // ceil(10/9) = 1.111s -> snaps up to 5s
		},
		{
			name:        "above max 2001 clamps to 2000",
			window:      1999 * time.Second,
			maxPoints:   2001,
			wantClamped: MaxMaxDataPoints,
			wantStep:    1 * time.Second, // 1999 / 1999 = 1s -> 2000 inclusive points
		},
		{
			name:        "above max 10000 clamps to 2000 and forces snap up",
			window:      2000 * time.Second,
			maxPoints:   10000,
			wantClamped: MaxMaxDataPoints,
			wantStep:    5 * time.Second, // ceil(2000/1999) > 1s -> snaps up to 5s
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ComputeRangeStep(start, start.Add(tc.window), 0, tc.maxPoints)
			if err != nil {
				t.Fatalf("ComputeRangeStep returned unexpected error: %v", err)
			}
			if got != tc.wantStep {
				t.Fatalf("step = %v, want %v", got, tc.wantStep)
			}
			// Prometheus query_range includes both start and end endpoints: floor(window/step)+1.
			points := int64(tc.window/got) + 1
			if points > int64(tc.wantClamped) {
				t.Fatalf("point count %d exceeds clamped maxDataPoints %d (window=%v step=%v)", points, tc.wantClamped, tc.window, got)
			}
		})
	}
}

func TestComputeRangeStep_InclusivePointBoundAlwaysRespected(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	windows := []time.Duration{
		1 * time.Second,
		9 * time.Second,
		10 * time.Second,
		15 * time.Minute,
		1 * time.Hour,
		24 * time.Hour,
		7 * 24 * time.Hour,
		30 * 24 * time.Hour,
		90 * 24 * time.Hour,
		366 * 24 * time.Hour,
	}
	maxPointsCases := []int{-5, 0, 1, 9, 10, 11, 50, 599, 600, 601, 1999, 2000, 5000}

	for _, window := range windows {
		for _, mp := range maxPointsCases {
			step, err := ComputeRangeStep(start, start.Add(window), 0, mp)
			if err != nil {
				t.Fatalf("window=%v mp=%d unexpected error: %v", window, mp, err)
			}
			effectiveMax := mp
			if effectiveMax <= 0 {
				effectiveMax = DefaultMaxDataPoints
			} else if effectiveMax < MinMaxDataPoints {
				effectiveMax = MinMaxDataPoints
			} else if effectiveMax > MaxMaxDataPoints {
				effectiveMax = MaxMaxDataPoints
			}
			// Inclusive endpoint formula used by Prometheus/VictoriaMetrics.
			points := int64(window/step) + 1
			if points > int64(effectiveMax) {
				t.Fatalf("window=%v mp=%d (clamped=%d) step=%v yielded %d points (> %d)",
					window, mp, effectiveMax, step, points, effectiveMax)
			}
		}
	}
}

func TestComputeRangeStep_LadderSnappingAcrossWindows(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		window    time.Duration
		maxPoints int
		wantStep  time.Duration
	}{
		{name: "15m default", window: 15 * time.Minute, maxPoints: 600, wantStep: 5 * time.Second},
		{name: "1h default", window: 1 * time.Hour, maxPoints: 600, wantStep: 10 * time.Second},
		{name: "24h default", window: 24 * time.Hour, maxPoints: 600, wantStep: 5 * time.Minute},
		{name: "7d default", window: 7 * 24 * time.Hour, maxPoints: 600, wantStep: 30 * time.Minute},
		{name: "30d default", window: 30 * 24 * time.Hour, maxPoints: 600, wantStep: 2 * time.Hour},
		{name: "90d default", window: 90 * 24 * time.Hour, maxPoints: 600, wantStep: 6 * time.Hour},
		{name: "366d default", window: 366 * 24 * time.Hour, maxPoints: 600, wantStep: 24 * time.Hour},
		{name: "366d with min points snaps above 24h to whole days", window: 366 * 24 * time.Hour, maxPoints: 10, wantStep: 41 * 24 * time.Hour},
		{name: "15m with 2000 points", window: 15 * time.Minute, maxPoints: 2000, wantStep: 1 * time.Second},
		{name: "24h with 2000 points", window: 24 * time.Hour, maxPoints: 2000, wantStep: 1 * time.Minute},
		{name: "90d with 10 points snaps to 10 days", window: 90 * 24 * time.Hour, maxPoints: 10, wantStep: 10 * 24 * time.Hour},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ComputeRangeStep(start, start.Add(tc.window), 0, tc.maxPoints)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.wantStep {
				t.Fatalf("window=%v maxPoints=%d: got %v, want %v", tc.window, tc.maxPoints, got, tc.wantStep)
			}
		})
	}
}

func TestComputeRangeStep_RequestedStepHonoredOnlyWhenLarger(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour) // snappedMin with 600 points = 5m

	gotSmaller, err := ComputeRangeStep(start, end, 30*time.Second, 600)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotSmaller != 5*time.Minute {
		t.Fatalf("smaller requestedStep should clamp up to 5m, got %v", gotSmaller)
	}

	gotEqual, err := ComputeRangeStep(start, end, 5*time.Minute, 600)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotEqual != 5*time.Minute {
		t.Fatalf("equal requestedStep should return 5m, got %v", gotEqual)
	}

	custom := 7*time.Minute + 30*time.Second
	gotLarger, err := ComputeRangeStep(start, end, custom, 600)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotLarger != custom {
		t.Fatalf("larger requestedStep should be honored verbatim: got %v, want %v", gotLarger, custom)
	}
}

func TestComputeRangeStep_ValidationErrors(t *testing.T) {
	t.Parallel()

	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	tests := []struct {
		name          string
		start         time.Time
		end           time.Time
		requestedStep time.Duration
	}{
		{name: "zero start", start: time.Time{}, end: base},
		{name: "zero end", start: base, end: time.Time{}},
		{name: "start equals end", start: base, end: base},
		{name: "start after end", start: base.Add(time.Minute), end: base},
		{name: "exceeds 366d by 1ns", start: base, end: base.Add(MaxMetricsRange + time.Nanosecond)},
		{name: "exceeds 366d by 1h", start: base, end: base.Add(367 * 24 * time.Hour)},
		{name: "negative requested step", start: base, end: base.Add(time.Hour), requestedStep: -time.Second},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := ComputeRangeStep(tc.start, tc.end, tc.requestedStep, 600)
			if !errors.Is(err, ErrBadQuery) {
				t.Fatalf("got err=%v, want errors.Is(_, ErrBadQuery)", err)
			}
		})
	}
}

func TestParseStepParam(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		want    time.Duration
		wantErr bool
	}{
		{name: "empty", input: "", want: 0},
		{name: "whitespace", input: "   ", want: 0},
		{name: "auto lowercase", input: "auto", want: 0},
		{name: "auto uppercase padded", input: "  AUTO  ", want: 0},
		{name: "plain seconds integer", input: "15", want: 15 * time.Second},
		{name: "plain seconds decimal", input: "0.5", want: 500 * time.Millisecond},
		{name: "go duration seconds", input: "30s", want: 30 * time.Second},
		{name: "go duration minutes", input: "5m", want: 5 * time.Minute},
		{name: "go duration hours", input: "1h", want: 1 * time.Hour},
		{name: "day suffix 1d", input: "1d", want: 24 * time.Hour},
		{name: "day suffix 7d uppercase", input: "7D", want: 7 * 24 * time.Hour},
		{name: "day suffix fractional", input: "1.5d", want: 36 * time.Hour},
		{name: "day suffix max 366d", input: "366d", want: 366 * 24 * time.Hour},
		{name: "invalid zero seconds", input: "0", wantErr: true},
		{name: "invalid negative seconds", input: "-5", wantErr: true},
		{name: "invalid negative duration", input: "-10s", wantErr: true},
		{name: "invalid zero duration", input: "0s", wantErr: true},
		{name: "invalid zero days", input: "0d", wantErr: true},
		{name: "invalid negative days", input: "-1d", wantErr: true},
		{name: "invalid over 366 days", input: "367d", wantErr: true},
		{name: "invalid over 366d in seconds", input: "31622401", wantErr: true},
		{name: "invalid over 366d in hours", input: "8785h", wantErr: true},
		{name: "invalid NaN", input: "NaN", wantErr: true},
		{name: "invalid Inf", input: "Inf", wantErr: true},
		{name: "invalid -Inf", input: "-Inf", wantErr: true},
		{name: "invalid text", input: "fast", wantErr: true},
		{name: "invalid unit week", input: "1w", wantErr: true},
		{name: "invalid NaNd", input: "NaNd", wantErr: true},
		{name: "invalid sub-nanosecond", input: "0.0000000001", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseStepParam(tc.input)
			if tc.wantErr {
				if !errors.Is(err, ErrBadQuery) {
					t.Fatalf("ParseStepParam(%q): got err=%v, want ErrBadQuery", tc.input, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseStepParam(%q): unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Fatalf("ParseStepParam(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}
