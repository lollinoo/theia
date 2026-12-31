package monitoringquery

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lollinoo/theia/internal/domain"
)

func noRedirectClient(srv *httptest.Server) *http.Client {
	c := srv.Client()
	c.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return c
}

func TestSamplePoint_JSONMarshalingAndDecoding(t *testing.T) {
	t.Parallel()

	nan := math.NaN()
	posInf := math.Inf(1)
	negInf := math.Inf(-1)
	finite := 42.5

	tests := []struct {
		name string
		pt   SamplePoint
		want string
	}{
		{name: "finite", pt: NewSamplePoint(1700000000123, finite), want: "[1700000000123,42.5]"},
		{name: "NaN via constructor", pt: NewSamplePoint(1000, nan), want: "[1000,null]"},
		{name: "positive Inf via constructor", pt: NewSamplePoint(1000, posInf), want: "[1000,null]"},
		{name: "negative Inf via constructor", pt: NewSamplePoint(1000, negInf), want: "[1000,null]"},
		{name: "NaN via raw struct pointer", pt: SamplePoint{TimestampMS: 2000, Value: &nan}, want: "[2000,null]"},
		{name: "posInf via raw struct pointer", pt: SamplePoint{TimestampMS: 2000, Value: &posInf}, want: "[2000,null]"},
		{name: "negInf via raw struct pointer", pt: SamplePoint{TimestampMS: 2000, Value: &negInf}, want: "[2000,null]"},
		{name: "nil value", pt: SamplePoint{TimestampMS: 3000, Value: nil}, want: "[3000,null]"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, err := json.Marshal(tc.pt)
			if err != nil {
				t.Fatalf("MarshalJSON failed: %v", err)
			}
			if string(b) != tc.want {
				t.Fatalf("MarshalJSON = %s, want %s", string(b), tc.want)
			}

			var decoded SamplePoint
			if err := json.Unmarshal(b, &decoded); err != nil {
				t.Fatalf("UnmarshalJSON(%s) failed: %v", string(b), err)
			}
			if decoded.TimestampMS != tc.pt.TimestampMS {
				t.Fatalf("decoded TimestampMS = %d, want %d", decoded.TimestampMS, tc.pt.TimestampMS)
			}
			if tc.pt.Value == nil || math.IsNaN(*tc.pt.Value) || math.IsInf(*tc.pt.Value, 0) {
				if decoded.Value != nil {
					t.Fatalf("decoded Value = %v, want nil", *decoded.Value)
				}
			} else if decoded.Value == nil || *decoded.Value != *tc.pt.Value {
				t.Fatalf("decoded Value = %v, want %v", decoded.Value, *tc.pt.Value)
			}
		})
	}
}

func TestPromAdapter_InstantQuery_POSTAnd405FallbackAndSorting(t *testing.T) {
	t.Parallel()

	var (
		callCount int32
		methods   []string
		gotQuery  string
		gotTime   string
		gotCT     string
	)
	ts := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&callCount, 1)
		methods = append(methods, r.Method)
		if r.URL.Path != "/api/v1/query" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if n == 1 {
			gotCT = r.Header.Get("Content-Type")
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			gotQuery = r.PostForm.Get("query")
			gotTime = r.PostForm.Get("time")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Query().Get("query") != "theia_device_up" {
			t.Errorf("fallback GET query = %q, want theia_device_up", r.URL.Query().Get("query"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"status": "success",
			"warnings": ["partial"],
			"data": {
				"resultType": "vector",
				"result": [
					{"metric": {"__name__": "theia_device_up", "hostname": "rtr-b", "zone": "east"}, "value": [1700000001.5, "NaN"]},
					{"metric": {"__name__": "theia_device_up", "hostname": "rtr-a", "zone": "west"}, "value": [1700000001.5, "+Inf"]},
					{"metric": {"__name__": "theia_device_up", "hostname": "rtr-c", "zone": "north"}, "value": [1700000001.5, "-Inf"]},
					{"metric": {"__name__": "theia_device_up", "hostname": "rtr-0", "zone": "core"}, "value": [1700000001.5, 1]}
				]
			}
		}`)
	}))
	defer srv.Close()

	adapter := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
	res, err := adapter.InstantQuery(context.Background(), InstantQueryRequest{
		Query: "theia_device_up",
		Time:  ts,
	})
	if err != nil {
		t.Fatalf("InstantQuery failed: %v", err)
	}
	if len(methods) != 2 || methods[0] != http.MethodPost || methods[1] != http.MethodGet {
		t.Fatalf("methods = %v, want [POST GET]", methods)
	}
	if gotCT != "application/x-www-form-urlencoded" {
		t.Fatalf("Content-Type = %q, want application/x-www-form-urlencoded", gotCT)
	}
	if gotQuery != "theia_device_up" || gotTime != ts.Format(time.RFC3339Nano) {
		t.Fatalf("POST form mismatch: query=%q time=%q", gotQuery, gotTime)
	}
	if res.ResultType != "vector" || len(res.Series) != 4 {
		t.Fatalf("unexpected result: type=%q len=%d", res.ResultType, len(res.Series))
	}
	if len(res.Warnings) != 1 || res.Warnings[0] != "partial" {
		t.Fatalf("warnings = %v, want [partial]", res.Warnings)
	}

	wantOrder := []string{"rtr-0", "rtr-a", "rtr-b", "rtr-c"}
	for i, wantHost := range wantOrder {
		if res.Series[i].Metric["hostname"] != wantHost {
			t.Fatalf("series[%d].hostname = %q, want %q", i, res.Series[i].Metric["hostname"], wantHost)
		}
	}

	// Verify rtr-0 has finite value 1 while NaN/+Inf/-Inf marshal to JSON null.
	if res.Series[0].Value.Value == nil || *res.Series[0].Value.Value != 1 {
		t.Fatalf("rtr-0 value = %v, want 1", res.Series[0].Value.Value)
	}
	for i := 1; i <= 3; i++ {
		if res.Series[i].Value.Value != nil {
			t.Fatalf("series[%d] expected nil for non-finite value, got %v", i, *res.Series[i].Value.Value)
		}
		raw, _ := json.Marshal(res.Series[i].Value)
		if string(raw) != "[1700000001500,null]" {
			t.Fatalf("series[%d] marshaled = %s, want [1700000001500,null]", i, string(raw))
		}
	}
}

func TestPromAdapter_InstantQuery_ScalarAndMatrixAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("scalar", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"scalar","result":[1700000000,"3.14"]}}`)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypeVictoriaMetrics, noRedirectClient(srv), 5*time.Second)
		res, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "scalar(3.14)"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.ResultType != "scalar" || len(res.Series) != 1 || res.Series[0].Value.Value == nil || *res.Series[0].Value.Value != 3.14 {
			t.Fatalf("unexpected scalar result: %+v", res)
		}
	})

	t.Run("matrix skips empty and uses last point", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{
				"status":"success",
				"data":{
					"resultType":"matrix",
					"result":[
						{"metric":{"host":"b"},"values":[[10,"1"],[20,"9"]]},
						{"metric":{"host":"empty"},"values":[]},
						{"metric":{"host":"a"},"values":[[10,"2"],[20,"NaN"]]}
					]
				}
			}`)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		res, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "up[5m]"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(res.Series) != 2 || res.Series[0].Metric["host"] != "a" || res.Series[1].Metric["host"] != "b" {
			t.Fatalf("unexpected matrix series: %+v", res.Series)
		}
		if res.Series[0].Value.Value != nil {
			t.Fatalf("expected nil for NaN point, got %v", *res.Series[0].Value.Value)
		}
		if res.Series[1].Value.Value == nil || *res.Series[1].Value.Value != 9 {
			t.Fatalf("expected last point 9, got %+v", res.Series[1].Value)
		}
	})

	t.Run("unsupported resultType returns ErrBadQuery", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"string","result":[1700,"hi"]}}`)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "foo"})
		if !errors.Is(err, ErrBadQuery) {
			t.Fatalf("got err=%v, want ErrBadQuery", err)
		}
	})

	t.Run("bad_data status error returns ErrBadQuery", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"status":"error","errorType":"bad_data","error":"parse error"}`)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "invalid("})
		if !errors.Is(err, ErrBadQuery) {
			t.Fatalf("got err=%v, want ErrBadQuery", err)
		}
	})

	t.Run("empty query rejected without upstream call", func(t *testing.T) {
		t.Parallel()
		a := NewPromAdapter("ds-1", "http://127.0.0.1:1", domain.DatasourceTypePrometheus, http.DefaultClient, time.Second)
		_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "   "})
		if !errors.Is(err, ErrBadQuery) {
			t.Fatalf("got err=%v, want ErrBadQuery", err)
		}
	})

	t.Run("HTTP 400 401 500 and invalid JSON", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			status  int
			body    string
			wantErr error
		}{
			{name: "400 bad query", status: http.StatusBadRequest, body: `{"error":"syntax err"}`, wantErr: ErrBadQuery},
			{name: "401 auth failed", status: http.StatusUnauthorized, body: `unauthorized`, wantErr: ErrUpstreamFailed},
			{name: "500 upstream error", status: http.StatusInternalServerError, body: ``, wantErr: ErrUpstreamFailed},
			{name: "200 invalid JSON", status: http.StatusOK, body: `{bad`, wantErr: ErrUpstreamFailed},
		}
		for _, tc := range cases {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
			_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"})
			srv.Close()
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("%s: got err=%v, want %v", tc.name, err, tc.wantErr)
			}
		}
	})
}

func TestPromAdapter_RangeQuery_FormAndFallbackAndSorting(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(1 * time.Hour)
	var seenMethods []string
	var seenStep string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethods = append(seenMethods, r.Method)
		if r.URL.Path != "/api/v1/query_range" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		seenStep = r.URL.Query().Get("step")
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"status": "success",
			"data": {
				"resultType": "matrix",
				"result": [
					{"metric": {"if_name": "ether2"}, "values": [[1700000000, "10"], [1700000010, "NaN"]]},
					{"metric": {"if_name": "ether1"}, "values": [[1700000000, "5"], [1700000010, "+Inf"]]}
				]
			}
		}`)
	}))
	defer srv.Close()

	adapter := NewPromAdapter("ds-vm", srv.URL, domain.DatasourceTypeVictoriaMetrics, noRedirectClient(srv), 5*time.Second)
	res, err := adapter.RangeQuery(context.Background(), RangeQueryRequest{
		Query:         "rate(theia_interface_rx_bytes_total[5m])",
		Start:         start,
		End:           end,
		MaxDataPoints: 600,
	})
	if err != nil {
		t.Fatalf("RangeQuery failed: %v", err)
	}
	if len(seenMethods) != 2 || seenMethods[0] != http.MethodPost || seenMethods[1] != http.MethodGet {
		t.Fatalf("methods = %v, want [POST GET]", seenMethods)
	}
	if seenStep != "10" || res.StepSeconds != 10 {
		t.Fatalf("step mismatch: upstream=%q result=%d", seenStep, res.StepSeconds)
	}
	if len(res.Series) != 2 || res.Series[0].Metric["if_name"] != "ether1" || res.Series[1].Metric["if_name"] != "ether2" {
		t.Fatalf("series not deterministically sorted: %+v", res.Series)
	}
	if res.Series[0].Values[1].Value != nil || res.Series[1].Values[1].Value != nil {
		t.Fatalf("expected non-finite sample values to decode to nil")
	}

	// Invalid range must fail before making any upstream request.
	_, err = adapter.RangeQuery(context.Background(), RangeQueryRequest{
		Query: "up",
		Start: end,
		End:   start,
	})
	if !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery for invalid range, got %v", err)
	}
}

func TestPromAdapter_LabelsAndLabelValues(t *testing.T) {
	t.Parallel()

	var (
		labelsMethod   string
		gotEscapedPath string
		gotLimit       string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/api/v1/labels":
			labelsMethod = r.Method
			_, _ = io.WriteString(w, `{"status":"success","data":["zone","__name__","hostname"]}`)
		case strings.HasPrefix(r.URL.RawPath, "/api/v1/label/") || strings.HasPrefix(r.URL.Path, "/api/v1/label/"):
			gotEscapedPath = r.URL.EscapedPath()
			gotLimit = r.URL.Query().Get("limit")
			_, _ = io.WriteString(w, `{"status":"success","data":["rtr-1","rtr-2"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	adapter := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypeVictoriaMetrics, noRedirectClient(srv), 5*time.Second)

	labels, err := adapter.Labels(context.Background(), LabelsRequest{Match: []string{`{job="theia"}`}})
	if err != nil {
		t.Fatalf("Labels failed: %v", err)
	}
	if labelsMethod != http.MethodPost {
		t.Fatalf("Labels method = %s, want POST", labelsMethod)
	}
	wantLabels := []string{"__name__", "hostname", "zone"}
	if strings.Join(labels.Labels, ",") != strings.Join(wantLabels, ",") {
		t.Fatalf("labels = %v, want %v", labels.Labels, wantLabels)
	}

	vals, err := adapter.LabelValues(context.Background(), LabelValuesRequest{
		Label: "meta/role",
		Limit: 99999,
	})
	if err != nil {
		t.Fatalf("LabelValues failed: %v", err)
	}
	if gotEscapedPath != "/api/v1/label/meta%2Frole/values" {
		t.Fatalf("escaped path = %q, want /api/v1/label/meta%%2Frole/values", gotEscapedPath)
	}
	if gotLimit != fmt.Sprintf("%d", MaxSeriesLimit) {
		t.Fatalf("limit = %q, want %d", gotLimit, MaxSeriesLimit)
	}
	if len(vals.Values) != 2 || vals.Label != "meta/role" {
		t.Fatalf("unexpected LabelValues result: %+v", vals)
	}

	if _, err := adapter.LabelValues(context.Background(), LabelValuesRequest{Label: "  "}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery for blank label, got %v", err)
	}
	for _, badLabel := range []string{".", "..", "bad\nlabel", "bad\rlabel", "bad\x00label"} {
		if _, err := adapter.LabelValues(context.Background(), LabelValuesRequest{Label: badLabel}); !errors.Is(err, ErrBadQuery) {
			t.Fatalf("label %q: expected ErrBadQuery, got %v", badLabel, err)
		}
	}
}

func TestPromAdapter_SanitizesEnvError(t *testing.T) {
	t.Parallel()

	longSecretErr := "failed auth: Authorization: Bearer super-secret-jwt-token " + strings.Repeat("x", 1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":    "error",
			"errorType": "bad_data",
			"error":     longSecretErr,
		})
	}))
	defer srv.Close()

	a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
	_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"})
	if !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery, got %v", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "super-secret-jwt-token") {
		t.Fatalf("env.Error leaked Bearer token: %s", msg)
	}
	if !strings.Contains(msg, "Bearer [REDACTED]") {
		t.Fatalf("expected redacted Bearer token in %q", msg)
	}
	if len(msg) > 350 {
		t.Fatalf("expected truncated error message, got len=%d", len(msg))
	}
}

func TestPromAdapter_Series_LimitClampingTruncatedAndSorting(t *testing.T) {
	t.Parallel()

	var capturedLimits []string
	var returnCount int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		capturedLimits = append(capturedLimits, r.PostForm.Get("limit"))
		items := make([]map[string]string, 0, returnCount)
		for i := returnCount - 1; i >= 0; i-- {
			items = append(items, map[string]string{
				"__name__": "theia_device_up",
				"idx":      fmt.Sprintf("%04d", i),
			})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   items,
		})
	}))
	defer srv.Close()

	adapter := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)

	// Missing match selector rejected.
	if _, err := adapter.Series(context.Background(), SeriesRequest{Match: []string{"  "}}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery for empty match, got %v", err)
	}

	// Default limit (500) + truncated=false when within bound.
	returnCount = 3
	resDefault, err := adapter.Series(context.Background(), SeriesRequest{Match: []string{"theia_device_up"}})
	if err != nil {
		t.Fatalf("Series default failed: %v", err)
	}
	if resDefault.Truncated || len(resDefault.Series) != 3 {
		t.Fatalf("unexpected default series result: len=%d truncated=%v", len(resDefault.Series), resDefault.Truncated)
	}
	if resDefault.Series[0]["idx"] != "0000" || resDefault.Series[2]["idx"] != "0002" {
		t.Fatalf("series not sorted deterministically: %+v", resDefault.Series)
	}

	// Over-limit request clamped to MaxSeriesLimit (2000) and upstream returning 2005 sets truncated=true.
	returnCount = MaxSeriesLimit + 5
	resClamped, err := adapter.Series(context.Background(), SeriesRequest{
		Match: []string{"theia_device_up"},
		Limit: 9999,
	})
	if err != nil {
		t.Fatalf("Series clamped failed: %v", err)
	}
	if !resClamped.Truncated {
		t.Fatalf("expected Truncated=true when upstream returns %d > %d", returnCount, MaxSeriesLimit)
	}
	if len(resClamped.Series) != MaxSeriesLimit {
		t.Fatalf("len(series) = %d, want %d", len(resClamped.Series), MaxSeriesLimit)
	}
	if resClamped.Series[0]["idx"] != "0000" || resClamped.Series[MaxSeriesLimit-1]["idx"] != "1999" {
		t.Fatalf("clamped series not sorted before truncation: first=%v last=%v",
			resClamped.Series[0], resClamped.Series[MaxSeriesLimit-1])
	}

	if len(capturedLimits) != 2 || capturedLimits[0] != "500" || capturedLimits[1] != "2000" {
		t.Fatalf("captured limits = %v, want [500 2000]", capturedLimits)
	}
}

func TestPromAdapter_ResponseTooLargeAndRedirectBlocked(t *testing.T) {
	t.Parallel()

	t.Run("exceeds 16 MiB returns ErrResponseTooLarge", func(t *testing.T) {
		t.Parallel()
		chunk := []byte(strings.Repeat("a", 64*1024))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			var written int64
			for written <= MaxResponseBytes {
				n, err := w.Write(chunk)
				if err != nil {
					return
				}
				written += int64(n)
			}
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypeVictoriaMetrics, noRedirectClient(srv), 10*time.Second)
		_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"})
		if !errors.Is(err, ErrResponseTooLarge) {
			t.Fatalf("got err=%v, want ErrResponseTooLarge", err)
		}
	})

	t.Run("3xx redirect returns ErrUpstreamRedirectBlocked", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-1", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		_, err := a.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"})
		if !errors.Is(err, ErrUpstreamRedirectBlocked) {
			t.Fatalf("got err=%v, want ErrUpstreamRedirectBlocked", err)
		}
	})
}

func TestAuthRoundTripper_AuthSchemesAndGuards(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		authType  domain.DatasourceAuthType
		basicUser string
		secrets   domain.DatasourceAuthSecrets
		orgID     string
		wantCheck func(t *testing.T, r *http.Request)
		wantErr   bool
	}{
		{
			name:     "none sends User-Agent only",
			authType: domain.DatasourceAuthNone,
			wantCheck: func(t *testing.T, r *http.Request) {
				if r.Header.Get("Authorization") != "" {
					t.Fatalf("unexpected Authorization header: %q", r.Header.Get("Authorization"))
				}
				if r.Header.Get("User-Agent") != ProxyUserAgent {
					t.Fatalf("User-Agent = %q, want %q", r.Header.Get("User-Agent"), ProxyUserAgent)
				}
			},
		},
		{
			name:      "basic auth header",
			authType:  domain.DatasourceAuthBasic,
			basicUser: "noc-reader",
			secrets:   domain.DatasourceAuthSecrets{BasicPassword: "s3cr3t-password"},
			wantCheck: func(t *testing.T, r *http.Request) {
				want := "Basic " + base64.StdEncoding.EncodeToString([]byte("noc-reader:s3cr3t-password"))
				if got := r.Header.Get("Authorization"); got != want {
					t.Fatalf("Authorization = %q, want %q", got, want)
				}
			},
		},
		{
			name:     "bearer token header",
			authType: domain.DatasourceAuthBearer,
			secrets:  domain.DatasourceAuthSecrets{BearerToken: "tok_live_abc123"},
			wantCheck: func(t *testing.T, r *http.Request) {
				if got := r.Header.Get("Authorization"); got != "Bearer tok_live_abc123" {
					t.Fatalf("Authorization = %q, want Bearer tok_live_abc123", got)
				}
			},
		},
		{
			name:     "custom headers plus loki X-Scope-OrgID",
			authType: domain.DatasourceAuthHeader,
			secrets: domain.DatasourceAuthSecrets{
				CustomHeaders: map[string]string{
					"X-API-Key":   "k-123",
					"X-Tenant-Id": "isp-core",
				},
			},
			orgID: "tenant-42",
			wantCheck: func(t *testing.T, r *http.Request) {
				if r.Header.Get("X-API-Key") != "k-123" || r.Header.Get("X-Tenant-Id") != "isp-core" {
					t.Fatalf("missing custom headers: %+v", r.Header)
				}
				if r.Header.Get("X-Scope-OrgID") != "tenant-42" {
					t.Fatalf("X-Scope-OrgID = %q, want tenant-42", r.Header.Get("X-Scope-OrgID"))
				}
			},
		},
		{
			name:     "forbidden custom header rejected",
			authType: domain.DatasourceAuthHeader,
			secrets:  domain.DatasourceAuthSecrets{CustomHeaders: map[string]string{"Host": "evil.example"}},
			wantErr:  true,
		},
		{
			name:     "CRLF custom header value rejected",
			authType: domain.DatasourceAuthHeader,
			secrets:  domain.DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-API-Key": "ok\r\nX-Evil: 1"}},
			wantErr:  true,
		},
		{
			name:     "unsupported auth_type rejected",
			authType: domain.DatasourceAuthType("oauth2"),
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var captured *http.Request
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				captured = r.Clone(context.Background())
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			client := noRedirectClient(srv)
			client.Transport = NewAuthRoundTripper(client.Transport, tc.authType, tc.basicUser, tc.secrets, tc.orgID)

			req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL+"/test", nil)
			resp, err := client.Do(req)
			if tc.wantErr {
				if err == nil {
					resp.Body.Close()
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			resp.Body.Close()
			if req.Header.Get("Authorization") != "" || req.Header.Get("X-API-Key") != "" {
				t.Fatalf("AuthRoundTripper must not mutate caller request headers")
			}
			tc.wantCheck(t, captured)
		})
	}
}

func TestPromAdapter_TestConnection_FallbackChainAndAuthFastFail(t *testing.T) {
	t.Parallel()

	t.Run("healthy plus buildinfo version", func(t *testing.T) {
		t.Parallel()
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			switch r.URL.Path {
			case "/-/healthy":
				w.WriteHeader(http.StatusOK)
			case "/api/v1/status/buildinfo":
				_, _ = io.WriteString(w, `{"status":"success","data":{"version":"1.159.0"}}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-vm", srv.URL, domain.DatasourceTypeVictoriaMetrics, noRedirectClient(srv), 5*time.Second)
		res := a.TestConnection(context.Background())
		if !res.OK || res.Status != ConnectionTestOK || res.Version != "1.159.0" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if !strings.Contains(res.Message, "VictoriaMetrics") {
			t.Fatalf("expected VictoriaMetrics label in message, got %q", res.Message)
		}
		if strings.Join(paths, ",") != "/-/healthy,/api/v1/status/buildinfo" {
			t.Fatalf("paths = %v", paths)
		}
	})

	t.Run("fallback healthy 404 to buildinfo 200", func(t *testing.T) {
		t.Parallel()
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			switch r.URL.Path {
			case "/-/healthy":
				http.NotFound(w, r)
			case "/api/v1/status/buildinfo":
				_, _ = io.WriteString(w, `{"status":"success","data":{"version":"2.55.0"}}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-p", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		res := a.TestConnection(context.Background())
		if !res.OK || res.Status != ConnectionTestOK || res.Version != "2.55.0" {
			t.Fatalf("unexpected result: %+v", res)
		}
		if strings.Join(paths, ",") != "/-/healthy,/api/v1/status/buildinfo" {
			t.Fatalf("paths = %v", paths)
		}
	})

	t.Run("fallback healthy 405 to buildinfo 404 to vector(1) with 405 GET fallback", func(t *testing.T) {
		t.Parallel()
		var trace []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			trace = append(trace, r.Method+" "+r.URL.Path)
			switch r.URL.Path {
			case "/-/healthy":
				w.WriteHeader(http.StatusMethodNotAllowed)
			case "/api/v1/status/buildinfo":
				w.WriteHeader(http.StatusNotFound)
			case "/api/v1/query":
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				if r.URL.Query().Get("query") != "vector(1)" {
					t.Errorf("probe query = %q, want vector(1)", r.URL.Query().Get("query"))
				}
				_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-p", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		res := a.TestConnection(context.Background())
		if !res.OK || res.Status != ConnectionTestOK {
			t.Fatalf("unexpected result: %+v", res)
		}
		wantTrace := "GET /-/healthy,GET /api/v1/status/buildinfo,POST /api/v1/query,GET /api/v1/query"
		if strings.Join(trace, ",") != wantTrace {
			t.Fatalf("probe trace = %v, want %s", trace, wantTrace)
		}
	})

	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(fmt.Sprintf("fast-fail %d at healthy without fallback", status), func(t *testing.T) {
			t.Parallel()
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				w.WriteHeader(status)
			}))
			defer srv.Close()

			a := NewPromAdapter("ds-p", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
			res := a.TestConnection(context.Background())
			if res.OK || res.Status != ConnectionTestAuthFailed {
				t.Fatalf("got %+v, want status=auth_failed ok=false", res)
			}
			if got := atomic.LoadInt32(&hits); got != 1 {
				t.Fatalf("expected exactly 1 probe request on %d, got %d", status, got)
			}
		})
	}

	t.Run("fast-fail 403 at buildinfo without vector fallback", func(t *testing.T) {
		t.Parallel()
		var paths []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paths = append(paths, r.URL.Path)
			if r.URL.Path == "/-/healthy" {
				http.NotFound(w, r)
				return
			}
			w.WriteHeader(http.StatusForbidden)
		}))
		defer srv.Close()

		a := NewPromAdapter("ds-p", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
		res := a.TestConnection(context.Background())
		if res.OK || res.Status != ConnectionTestAuthFailed {
			t.Fatalf("got %+v, want auth_failed", res)
		}
		if strings.Join(paths, ",") != "/-/healthy,/api/v1/status/buildinfo" {
			t.Fatalf("unexpected fallback after 403: %v", paths)
		}
	})

	t.Run("redirect and 500 fail without fallback", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			status int
		}{
			{name: "302 redirect", status: http.StatusFound},
			{name: "500 error", status: http.StatusInternalServerError},
		} {
			var hits int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&hits, 1)
				if tc.status == http.StatusFound {
					w.Header().Set("Location", "http://127.0.0.1:1/")
				}
				w.WriteHeader(tc.status)
			}))
			a := NewPromAdapter("ds-p", srv.URL, domain.DatasourceTypePrometheus, noRedirectClient(srv), 5*time.Second)
			res := a.TestConnection(context.Background())
			srv.Close()
			if res.OK || res.Status != ConnectionTestError {
				t.Fatalf("%s: got %+v, want status=error", tc.name, res)
			}
			if atomic.LoadInt32(&hits) != 1 {
				t.Fatalf("%s: expected 1 hit, got %d", tc.name, hits)
			}
		}
	})
}
