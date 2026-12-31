package remotewrite

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/klauspost/compress/snappy"
	"google.golang.org/protobuf/encoding/protowire"
)

const maxEncodedLabelValueBytes = 1024

// EncodedBatch holds one Snappy-compressed prompb.WriteRequest payload and its sample count.
type EncodedBatch struct {
	Payload     []byte
	SampleCount int
}

// EncodeBatches sanitizes samples, encodes them into Prometheus Remote Write v1
// protobuf wire format, splits by maxSamples and maxRawBytes, and Snappy-compresses
// each batch. Returns the compressed batches and count of dropped invalid samples.
func EncodeBatches(samples []Sample, maxSamples, maxRawBytes int) ([]EncodedBatch, int) {
	if len(samples) == 0 {
		return nil, 0
	}
	if maxSamples <= 0 {
		maxSamples = DefaultBatchSize
	}
	if maxRawBytes <= 0 {
		maxRawBytes = DefaultMaxBatchBytes
	}

	var (
		batches        []EncodedBatch
		droppedInvalid int
		batchCount     int

		reqBuf    = make([]byte, 0, min(maxRawBytes, 64<<10))
		tsBuf     = make([]byte, 0, 256)
		lblBuf    = make([]byte, 0, 64)
		smpBuf    = make([]byte, 0, 32)
		sanitized = make([]Label, 0, 16)
	)

	flush := func() {
		if batchCount == 0 {
			return
		}
		batches = append(batches, EncodedBatch{
			Payload:     snappy.Encode(nil, reqBuf),
			SampleCount: batchCount,
		})
		reqBuf = reqBuf[:0]
		batchCount = 0
	}

	for _, s := range samples {
		if s.TimestampMs <= 0 || math.IsNaN(s.Value) || math.IsInf(s.Value, 0) {
			droppedInvalid++
			continue
		}

		sanitized = sanitizeLabels(sanitized[:0], s.Labels)
		if !hasMetricName(sanitized) {
			droppedInvalid++
			continue
		}

		// Encode Sample: field 1 = double value (fixed64), field 2 = int64 timestamp ms (varint).
		val := s.Value
		if val == 0 {
			val = 0 // normalize -0.0 to +0.0
		}
		smpBuf = smpBuf[:0]
		smpBuf = protowire.AppendTag(smpBuf, 1, protowire.Fixed64Type)
		smpBuf = protowire.AppendFixed64(smpBuf, math.Float64bits(val))
		smpBuf = protowire.AppendTag(smpBuf, 2, protowire.VarintType)
		smpBuf = protowire.AppendVarint(smpBuf, uint64(s.TimestampMs))

		// Encode TimeSeries: field 1 = repeated Label, field 2 = repeated Sample.
		tsBuf = tsBuf[:0]
		for _, lbl := range sanitized {
			lblBuf = lblBuf[:0]
			lblBuf = protowire.AppendTag(lblBuf, 1, protowire.BytesType)
			lblBuf = protowire.AppendString(lblBuf, lbl.Name)
			lblBuf = protowire.AppendTag(lblBuf, 2, protowire.BytesType)
			lblBuf = protowire.AppendString(lblBuf, lbl.Value)

			tsBuf = protowire.AppendTag(tsBuf, 1, protowire.BytesType)
			tsBuf = protowire.AppendBytes(tsBuf, lblBuf)
		}
		tsBuf = protowire.AppendTag(tsBuf, 2, protowire.BytesType)
		tsBuf = protowire.AppendBytes(tsBuf, smpBuf)

		// WriteRequest field 1 tag is 1 byte (0x0a) plus length-prefixed tsBuf.
		entryBytes := 1 + protowire.SizeBytes(len(tsBuf))
		if batchCount >= maxSamples || (batchCount > 0 && len(reqBuf)+entryBytes > maxRawBytes) {
			flush()
		}

		reqBuf = protowire.AppendTag(reqBuf, 1, protowire.BytesType)
		reqBuf = protowire.AppendBytes(reqBuf, tsBuf)
		batchCount++
	}

	flush()
	return batches, droppedInvalid
}

// sanitizeLabels strips empty names/values, sanitizes invalid UTF-8, caps
// oversized label values, sorts lexicographically by Name, and deduplicates
// identical names keeping the last value.
func sanitizeLabels(dst, src []Label) []Label {
	for _, l := range src {
		if l.Name == "" || l.Value == "" {
			continue
		}
		if !utf8.ValidString(l.Name) {
			l.Name = strings.ToValidUTF8(l.Name, "\uFFFD")
		}
		if !utf8.ValidString(l.Value) {
			l.Value = strings.ToValidUTF8(l.Value, "\uFFFD")
		}
		if len(l.Value) > maxEncodedLabelValueBytes {
			cut := maxEncodedLabelValueBytes
			for cut > 0 && !utf8.RuneStart(l.Value[cut]) {
				cut--
			}
			l.Value = l.Value[:cut]
			if l.Value == "" {
				continue
			}
		}
		dst = append(dst, l)
	}
	if len(dst) <= 1 {
		return dst
	}
	slices.SortStableFunc(dst, func(a, b Label) int {
		return cmp.Compare(a.Name, b.Name)
	})
	out := dst[:0]
	for _, l := range dst {
		if len(out) > 0 && out[len(out)-1].Name == l.Name {
			out[len(out)-1].Value = l.Value
		} else {
			out = append(out, l)
		}
	}
	return out
}

func hasMetricName(sorted []Label) bool {
	_, found := slices.BinarySearchFunc(sorted, "__name__", func(l Label, target string) int {
		return cmp.Compare(l.Name, target)
	})
	return found
}
