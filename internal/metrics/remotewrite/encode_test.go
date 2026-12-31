package remotewrite

import (
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/klauspost/compress/snappy"
	"google.golang.org/protobuf/encoding/protowire"
)

type decodedSample struct {
	Value       float64
	TimestampMs int64
}

type decodedTimeSeries struct {
	Labels  []Label
	Samples []decodedSample
}

func decodeWriteRequestBatch(t *testing.T, compressed []byte) []decodedTimeSeries {
	t.Helper()

	raw, err := snappy.Decode(nil, compressed)
	if err != nil {
		t.Fatalf("snappy.Decode failed: %v", err)
	}

	var series []decodedTimeSeries
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			t.Fatalf("ConsumeTag(WriteRequest) failed: %v", protowire.ParseError(n))
		}
		raw = raw[n:]
		if num != 1 || typ != protowire.BytesType {
			t.Fatalf("unexpected WriteRequest field %d wireType %d", num, typ)
		}
		tsBytes, n := protowire.ConsumeBytes(raw)
		if n < 0 {
			t.Fatalf("ConsumeBytes(TimeSeries) failed: %v", protowire.ParseError(n))
		}
		raw = raw[n:]
		series = append(series, decodeTimeSeries(t, tsBytes))
	}
	return series
}

func decodeTimeSeries(t *testing.T, b []byte) decodedTimeSeries {
	t.Helper()

	var ts decodedTimeSeries
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			t.Fatalf("ConsumeTag(TimeSeries) failed: %v", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.BytesType {
				t.Fatalf("Label wireType = %d, want BytesType", typ)
			}
			lblBytes, n := protowire.ConsumeBytes(b)
			if n < 0 {
				t.Fatalf("ConsumeBytes(Label) failed: %v", protowire.ParseError(n))
			}
			b = b[n:]
			ts.Labels = append(ts.Labels, decodeLabel(t, lblBytes))
		case 2:
			if typ != protowire.BytesType {
				t.Fatalf("Sample wireType = %d, want BytesType", typ)
			}
			smpBytes, n := protowire.ConsumeBytes(b)
			if n < 0 {
				t.Fatalf("ConsumeBytes(Sample) failed: %v", protowire.ParseError(n))
			}
			b = b[n:]
			ts.Samples = append(ts.Samples, decodeSample(t, smpBytes))
		default:
			t.Fatalf("unexpected TimeSeries field %d", num)
		}
	}
	return ts
}

func decodeLabel(t *testing.T, b []byte) Label {
	t.Helper()

	var lbl Label
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			t.Fatalf("ConsumeTag(Label) failed: %v", protowire.ParseError(n))
		}
		b = b[n:]
		if typ != protowire.BytesType {
			t.Fatalf("Label subfield %d wireType = %d, want BytesType", num, typ)
		}
		v, n := protowire.ConsumeString(b)
		if n < 0 {
			t.Fatalf("ConsumeString(Label.%d) failed: %v", num, protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			lbl.Name = v
		case 2:
			lbl.Value = v
		default:
			t.Fatalf("unexpected Label field %d", num)
		}
	}
	return lbl
}

func decodeSample(t *testing.T, b []byte) decodedSample {
	t.Helper()

	var s decodedSample
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			t.Fatalf("ConsumeTag(Sample) failed: %v", protowire.ParseError(n))
		}
		b = b[n:]
		switch num {
		case 1:
			if typ != protowire.Fixed64Type {
				t.Fatalf("Sample.Value wireType = %d, want Fixed64Type", typ)
			}
			bits, n := protowire.ConsumeFixed64(b)
			if n < 0 {
				t.Fatalf("ConsumeFixed64(Sample.Value) failed: %v", protowire.ParseError(n))
			}
			b = b[n:]
			s.Value = math.Float64frombits(bits)
		case 2:
			if typ != protowire.VarintType {
				t.Fatalf("Sample.Timestamp wireType = %d, want VarintType", typ)
			}
			ts, n := protowire.ConsumeVarint(b)
			if n < 0 {
				t.Fatalf("ConsumeVarint(Sample.Timestamp) failed: %v", protowire.ParseError(n))
			}
			b = b[n:]
			s.TimestampMs = int64(ts)
		default:
			t.Fatalf("unexpected Sample field %d", num)
		}
	}
	return s
}

func TestEncodeBatches_Empty(t *testing.T) {
	batches, dropped := EncodeBatches(nil, 10, 1024)
	if len(batches) != 0 || dropped != 0 {
		t.Fatalf("EncodeBatches(nil) = (%d batches, %d dropped), want (0, 0)", len(batches), dropped)
	}
}

func TestEncodeBatches_RoundTripSortDedupAndNegZero(t *testing.T) {
	negZero := math.Copysign(0, -1)
	samples := []Sample{
		{
			Labels: []Label{
				{Name: "vendor", Value: "mikrotik"},
				{Name: "empty_val", Value: ""},
				{Name: "", Value: "orphan"},
				{Name: "hostname", Value: "old-host"},
				{Name: "__name__", Value: "theia_device_temperature_celsius"},
				{Name: "hostname", Value: "core-rtr-1"},
				{Name: "device_id", Value: "dev-1"},
			},
			Value:       negZero,
			TimestampMs: 1700000000123,
		},
		{
			Labels: []Label{
				{Name: "__name__", Value: "theia_device_temperature_celsius"},
				{Name: "vendor", Value: "mikrotik"},
			},
			Value:       -12.5,
			TimestampMs: 1700000000456,
		},
	}

	batches, dropped := EncodeBatches(samples, 100, 64<<10)
	if dropped != 0 {
		t.Fatalf("dropped = %d, want 0", dropped)
	}
	if len(batches) != 1 || batches[0].SampleCount != 2 {
		t.Fatalf("got %d batches (count=%d), want 1 batch with 2 samples", len(batches), batches[0].SampleCount)
	}

	decoded := decodeWriteRequestBatch(t, batches[0].Payload)
	if len(decoded) != 2 {
		t.Fatalf("decoded %d series, want 2", len(decoded))
	}

	wantLabels := []Label{
		{Name: "__name__", Value: "theia_device_temperature_celsius"},
		{Name: "device_id", Value: "dev-1"},
		{Name: "hostname", Value: "core-rtr-1"},
		{Name: "vendor", Value: "mikrotik"},
	}
	if !slices.Equal(decoded[0].Labels, wantLabels) {
		t.Fatalf("labels = %+v, want %+v", decoded[0].Labels, wantLabels)
	}
	if len(decoded[0].Samples) != 1 {
		t.Fatalf("samples len = %d, want 1", len(decoded[0].Samples))
	}
	gotZero := decoded[0].Samples[0].Value
	if math.Float64bits(gotZero) != 0 || math.Signbit(gotZero) {
		t.Fatalf("-0.0 was not normalized to +0.0: bits=%x", math.Float64bits(gotZero))
	}
	if decoded[0].Samples[0].TimestampMs != 1700000000123 {
		t.Fatalf("timestamp = %d, want 1700000000123", decoded[0].Samples[0].TimestampMs)
	}

	if decoded[1].Samples[0].Value != -12.5 {
		t.Fatalf("value = %v, want -12.5", decoded[1].Samples[0].Value)
	}
}

func TestEncodeBatches_FiltersInvalidSamples(t *testing.T) {
	validLabels := []Label{{Name: "__name__", Value: "theia_device_up"}}
	samples := []Sample{
		{Labels: validLabels, Value: math.NaN(), TimestampMs: 1000},
		{Labels: validLabels, Value: math.Inf(1), TimestampMs: 1000},
		{Labels: validLabels, Value: math.Inf(-1), TimestampMs: 1000},
		{Labels: validLabels, Value: 1, TimestampMs: 0},
		{Labels: validLabels, Value: 1, TimestampMs: -50},
		{Labels: nil, Value: 1, TimestampMs: 1000},
		{Labels: []Label{{Name: "host", Value: "r1"}}, Value: 1, TimestampMs: 1000},
		{Labels: []Label{{Name: "__name__", Value: ""}}, Value: 1, TimestampMs: 1000},
		{Labels: validLabels, Value: 1, TimestampMs: 2000},
	}

	batches, dropped := EncodeBatches(samples, 100, 64<<10)
	if dropped != 8 {
		t.Fatalf("dropped = %d, want 8", dropped)
	}
	if len(batches) != 1 || batches[0].SampleCount != 1 {
		t.Fatalf("got %d batches, want 1 batch with 1 valid sample", len(batches))
	}

	decoded := decodeWriteRequestBatch(t, batches[0].Payload)
	if len(decoded) != 1 || decoded[0].Samples[0].TimestampMs != 2000 {
		t.Fatalf("unexpected decoded output: %+v", decoded)
	}
}

func TestEncodeBatches_SplitsByMaxSamples(t *testing.T) {
	samples := make([]Sample, 5)
	for i := range samples {
		samples[i] = Sample{
			Labels:      []Label{{Name: "__name__", Value: "theia_device_up"}},
			Value:       float64(i),
			TimestampMs: int64(1000 + i),
		}
	}

	batches, dropped := EncodeBatches(samples, 2, 64<<10)
	if dropped != 0 {
		t.Fatalf("dropped = %d, want 0", dropped)
	}
	if len(batches) != 3 {
		t.Fatalf("len(batches) = %d, want 3", len(batches))
	}
	wantCounts := []int{2, 2, 1}
	for i, want := range wantCounts {
		if batches[i].SampleCount != want {
			t.Fatalf("batch[%d].SampleCount = %d, want %d", i, batches[i].SampleCount, want)
		}
		decoded := decodeWriteRequestBatch(t, batches[i].Payload)
		if len(decoded) != want {
			t.Fatalf("batch[%d] decoded %d series, want %d", i, len(decoded), want)
		}
	}
}

func TestEncodeBatches_SplitsByMaxRawBytesAndAllowsSingleOversized(t *testing.T) {
	mkSample := func(ts int64, val string) Sample {
		return Sample{
			Labels: []Label{
				{Name: "__name__", Value: "theia_device_info"},
				{Name: "payload", Value: val},
			},
			Value:       1,
			TimestampMs: ts,
		}
	}

	// Each sample is ~60 bytes encoded; maxRawBytes=90 forces one per batch.
	samples := []Sample{
		mkSample(1000, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		mkSample(2000, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		mkSample(3000, "cccccccccccccccccccccccccccccc"),
	}
	batches, dropped := EncodeBatches(samples, 100, 90)
	if dropped != 0 {
		t.Fatalf("dropped = %d, want 0", dropped)
	}
	if len(batches) != 3 {
		t.Fatalf("len(batches) = %d, want 3", len(batches))
	}
	for i, b := range batches {
		raw, err := snappy.Decode(nil, b.Payload)
		if err != nil {
			t.Fatalf("batch[%d] snappy decode: %v", i, err)
		}
		if len(raw) > 90 {
			t.Fatalf("batch[%d] uncompressed len = %d > 90", i, len(raw))
		}
	}

	// Single entry larger than maxRawBytes must still be emitted in its own batch.
	oversized := []Sample{mkSample(4000, "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx")}
	batches, dropped = EncodeBatches(oversized, 100, 16)
	if dropped != 0 || len(batches) != 1 || batches[0].SampleCount != 1 {
		t.Fatalf("oversized result = (%d batches, %d dropped), want (1 batch, 0 dropped)", len(batches), dropped)
	}
}

func TestEncodeBatches_SanitizesInvalidUTF8AndCapsOversizedLabels(t *testing.T) {
	// Invalid Latin-1 bytes + >1024-byte multi-byte UTF-8 value must not poison the batch.
	invalidUTF8 := "ether1-\xff\xfe-uplink"
	oversizedUTF8 := strings.Repeat("a", maxEncodedLabelValueBytes-1) + "é" // 1025 bytes, splits 2-byte rune

	samples := []Sample{
		{
			Labels: []Label{
				{Name: "__name__", Value: "theia_interface_rx_bytes_total"},
				{Name: "if_name", Value: invalidUTF8},
				{Name: "sys_descr", Value: oversizedUTF8},
			},
			Value:       42,
			TimestampMs: 1700000000000,
		},
	}

	batches, dropped := EncodeBatches(samples, 100, 64<<10)
	if dropped != 0 || len(batches) != 1 || batches[0].SampleCount != 1 {
		t.Fatalf("got (%d batches, %d dropped), want (1, 0)", len(batches), dropped)
	}

	decoded := decodeWriteRequestBatch(t, batches[0].Payload)
	if len(decoded) != 1 {
		t.Fatalf("decoded %d series, want 1", len(decoded))
	}
	byKey := make(map[string]string, len(decoded[0].Labels))
	for _, l := range decoded[0].Labels {
		if !utf8.ValidString(l.Name) || !utf8.ValidString(l.Value) {
			t.Fatalf("non-UTF-8 label emitted: %q=%q", l.Name, l.Value)
		}
		byKey[l.Name] = l.Value
	}
	if byKey["if_name"] != "ether1-\uFFFD-uplink" {
		t.Fatalf("if_name = %q, want invalid UTF-8 replaced with U+FFFD", byKey["if_name"])
	}
	if len(byKey["sys_descr"]) != maxEncodedLabelValueBytes-1 {
		t.Fatalf("sys_descr len = %d, want %d (rune-safe cap)", len(byKey["sys_descr"]), maxEncodedLabelValueBytes-1)
	}
}
