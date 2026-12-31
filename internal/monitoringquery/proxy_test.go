package monitoringquery

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
	"github.com/lollinoo/theia/internal/victorialogs"
)

type fakeDatasourceRepo struct {
	mu      sync.Mutex
	items   map[string]domain.MonitoringDatasource
	secrets map[string]domain.DatasourceAuthSecrets
	decrypt int32
}

func newFakeDatasourceRepo() *fakeDatasourceRepo {
	return &fakeDatasourceRepo{
		items:   make(map[string]domain.MonitoringDatasource),
		secrets: make(map[string]domain.DatasourceAuthSecrets),
	}
}

func (r *fakeDatasourceRepo) put(ds domain.MonitoringDatasource, secrets domain.DatasourceAuthSecrets) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[ds.ID] = ds
	if !secrets.IsEmpty() {
		r.secrets[ds.ID] = secrets.Clone()
	}
}

func (r *fakeDatasourceRepo) List(ctx context.Context, kind domain.DatasourceKind) ([]domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.MonitoringDatasource, 0, len(r.items))
	for _, ds := range r.items {
		if kind == "" || ds.Kind == kind {
			out = append(out, ds)
		}
	}
	return out, nil
}

func (r *fakeDatasourceRepo) GetByID(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, ok := r.items[id]
	if !ok {
		return nil, domain.ErrMonitoringDatasourceNotFound
	}
	cp := ds
	return &cp, nil
}

func (r *fakeDatasourceRepo) GetByUID(ctx context.Context, uid string) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ds := range r.items {
		if ds.UID == uid {
			cp := ds
			return &cp, nil
		}
	}
	return nil, domain.ErrMonitoringDatasourceNotFound
}

func (r *fakeDatasourceRepo) GetDefaultByKind(ctx context.Context, kind domain.DatasourceKind) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ds := range r.items {
		if ds.Kind == kind && ds.IsDefault {
			cp := ds
			return &cp, nil
		}
	}
	return nil, domain.ErrMonitoringDatasourceNotFound
}

func (r *fakeDatasourceRepo) Create(ctx context.Context, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	return nil, errors.New("not implemented")
}

func (r *fakeDatasourceRepo) Update(ctx context.Context, id string, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	return nil, errors.New("not implemented")
}

func (r *fakeDatasourceRepo) SetDefault(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	return nil, errors.New("not implemented")
}

func (r *fakeDatasourceRepo) Delete(ctx context.Context, id string) error {
	return errors.New("not implemented")
}

func (r *fakeDatasourceRepo) EnsureSystemDatasources(ctx context.Context, vmURL, vlURL string) error {
	return nil
}

func (r *fakeDatasourceRepo) DecryptSecrets(ctx context.Context, ds *domain.MonitoringDatasource) (domain.DatasourceAuthSecrets, error) {
	atomic.AddInt32(&r.decrypt, 1)
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.secrets[ds.ID].Clone(), nil
}

type staticResolver map[string][]netip.Addr

func (s staticResolver) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	ips, ok := s[host]
	if !ok {
		return nil, fmt.Errorf("no DNS record for %s", host)
	}
	return ips, nil
}

// routeDialer maps RFC1918 fake addresses (so ExternalDatasourceURLPolicy passes)
// to local httptest server listeners without disabling SSRF validation.
func routeDialer(routes map[string]string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 5 * time.Second}
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if target, ok := routes[addr]; ok {
			return d.DialContext(ctx, network, target)
		}
		return d.DialContext(ctx, network, addr)
	}
}

func TestClientPool_ReuseFingerprintInvalidateEvictAndTail(t *testing.T) {
	t.Parallel()

	pool := NewClientPool(ClientPoolConfig{MaxEntries: 2})
	defer pool.Close()

	policy := security.ExternalDatasourceURLPolicy()
	ds1 := domain.MonitoringDatasource{
		ID:             "ds-1",
		Type:           domain.DatasourceTypePrometheus,
		URL:            "http://10.20.30.1:9090",
		AuthType:       domain.DatasourceAuthBearer,
		TimeoutSeconds: 10,
	}
	ds2 := domain.MonitoringDatasource{
		ID:             "ds-2",
		Type:           domain.DatasourceTypeLoki,
		URL:            "http://10.20.30.2:3100",
		AuthType:       domain.DatasourceAuthNone,
		TimeoutSeconds: 10,
	}
	ds3 := domain.MonitoringDatasource{
		ID:             "ds-3",
		Type:           domain.DatasourceTypeVictoriaMetrics,
		URL:            "http://10.20.30.3:8428",
		AuthType:       domain.DatasourceAuthNone,
		TimeoutSeconds: 10,
	}

	c1a := pool.GetClient(ds1, domain.DatasourceAuthSecrets{BearerToken: "a"}, policy)
	c1b := pool.GetClient(ds1, domain.DatasourceAuthSecrets{BearerToken: "a"}, policy)
	if c1a != c1b {
		t.Fatalf("expected pooled client reuse for unchanged datasource")
	}

	// Changing encrypted secret fingerprint replaces the pooled client.
	ds1Rotated := ds1
	ds1Rotated.EncryptedSecret = "theia:v1:rotated"
	c1c := pool.GetClient(ds1Rotated, domain.DatasourceAuthSecrets{BearerToken: "b"}, policy)
	if c1c == c1a {
		t.Fatalf("expected new client after fingerprint change")
	}

	// Streaming tail client uses Timeout==0 and is reused across calls.
	t1a := pool.GetTailClient(ds1Rotated, domain.DatasourceAuthSecrets{BearerToken: "b"}, policy)
	t1b := pool.GetTailClient(ds1Rotated, domain.DatasourceAuthSecrets{BearerToken: "b"}, policy)
	if t1a != t1b || t1a.Timeout != 0 {
		t.Fatalf("expected reused tail client with Timeout=0, got %p %p timeout=%v", t1a, t1b, t1a.Timeout)
	}

	// Invalidate forces rebuild on next lookup.
	pool.Invalidate("ds-1")
	c1d := pool.GetClient(ds1Rotated, domain.DatasourceAuthSecrets{BearerToken: "b"}, policy)
	if c1d == c1c {
		t.Fatalf("expected new client after Invalidate")
	}

	// Fill pool past MaxEntries=2; oldest entry (ds-1) should be evicted.
	time.Sleep(time.Millisecond)
	_ = pool.GetClient(ds2, domain.DatasourceAuthSecrets{}, policy)
	time.Sleep(time.Millisecond)
	_ = pool.GetClient(ds3, domain.DatasourceAuthSecrets{}, policy)
	c1e := pool.GetClient(ds1Rotated, domain.DatasourceAuthSecrets{BearerToken: "b"}, policy)
	if c1e == c1d {
		t.Fatalf("expected ds-1 to have been evicted by LRU past MaxEntries=2")
	}

	// Ephemeral client disables keep-alives and returns a cleanup callback.
	eph, cleanup := pool.BuildEphemeralClient(ds2, domain.DatasourceAuthSecrets{}, policy)
	defer cleanup()
	if eph == c1e {
		t.Fatalf("expected ephemeral client distinct from pooled client")
	}
	art, ok := eph.Transport.(*AuthRoundTripper)
	if !ok {
		t.Fatalf("expected AuthRoundTripper wrapping base transport")
	}
	baseTr, ok := art.base.(*http.Transport)
	if !ok || !baseTr.DisableKeepAlives {
		t.Fatalf("expected ephemeral transport with DisableKeepAlives=true")
	}
}

func TestService_RoutingByDefaultAndExplicitDatasourceID(t *testing.T) {
	t.Parallel()

	var (
		defaultVMHits int32
		extPromAuth   string
		lokiOrgID     string
		extVLHits     int32
	)

	defaultVMSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&defaultVMHits, 1)
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"src":"default-vm"},"value":[1700,"1"]}]}}`)
	}))
	defer defaultVMSrv.Close()

	extPromSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		extPromAuth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"src":"ext-prom"},"value":[1700,"2"]}]}}`)
	}))
	defer extPromSrv.Close()

	lokiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lokiOrgID = r.Header.Get("X-Scope-OrgID")
		switch r.URL.Path {
		case "/loki/api/v1/query_range":
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"streams","result":[{"stream":{"host":"edge-1"},"values":[["1700000001000000000","loki msg"]]}]}}`)
		case "/loki/api/v1/labels":
			_, _ = io.WriteString(w, `{"status":"success","data":["host"]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer lokiSrv.Close()

	extVLSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&extVLHits, 1)
		if r.URL.Path == "/select/logsql/query" {
			_, _ = io.WriteString(w, `{"_time":"2026-05-01T10:01:00Z","_msg":"ext vl msg","source_type":"syslog"}`)
			return
		}
		_, _ = io.WriteString(w, `{"values":[{"value":"severity"}]}`)
	}))
	defer extVLSrv.Close()

	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:        "sys-vm",
		UID:       domain.SystemDatasourceUIDVictoriaMetrics,
		Name:      "Bundled VM",
		Kind:      domain.DatasourceKindMetrics,
		Type:      domain.DatasourceTypeVictoriaMetrics,
		URL:       "", // Exercises bundled fallback URL.
		IsSystem:  true,
		IsDefault: true,
		AuthType:  domain.DatasourceAuthNone,
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:              "ext-prom",
		UID:             "prom-east",
		Name:            "External Prom",
		Kind:            domain.DatasourceKindMetrics,
		Type:            domain.DatasourceTypePrometheus,
		URL:             "http://10.99.0.10:9090",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:prom",
	}, domain.DatasourceAuthSecrets{BearerToken: "prom-secret"})
	repo.put(domain.MonitoringDatasource{
		ID:        "ext-loki",
		UID:       "loki-noc",
		Name:      "External Loki",
		Kind:      domain.DatasourceKindLogs,
		Type:      domain.DatasourceTypeLoki,
		URL:       "http://10.99.0.20:3100",
		IsDefault: true,
		AuthType:  domain.DatasourceAuthNone,
		Extra:     domain.DatasourceExtraConfig{OrgID: "noc-org"},
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:   "ext-vl",
		UID:  "vl-branch",
		Name: "External VL",
		Kind: domain.DatasourceKindLogs,
		Type: domain.DatasourceTypeVictoriaLogs,
		URL:  "http://10.99.0.30:9428",
	}, domain.DatasourceAuthSecrets{})

	svc := NewService(repo, ServiceConfig{
		BundledVictoriaMetricsURL: defaultVMSrv.URL,
		DialContext: routeDialer(map[string]string{
			"10.99.0.10:9090": extPromSrv.Listener.Addr().String(),
			"10.99.0.20:3100": lokiSrv.Listener.Addr().String(),
			"10.99.0.30:9428": extVLSrv.Listener.Addr().String(),
		}),
	})
	defer svc.Close()

	// Default metrics routing -> bundled VM via fallback URL.
	defRes, err := svc.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"})
	if err != nil {
		t.Fatalf("default InstantQuery failed: %v", err)
	}
	if defRes.DatasourceID != "sys-vm" || atomic.LoadInt32(&defaultVMHits) != 1 {
		t.Fatalf("expected routing to sys-vm, got id=%s hits=%d", defRes.DatasourceID, defaultVMHits)
	}

	// Explicit UID routing -> ext-prom with Bearer token.
	expRes, err := svc.InstantQuery(context.Background(), InstantQueryRequest{DatasourceID: "prom-east", Query: "up"})
	if err != nil {
		t.Fatalf("explicit UID InstantQuery failed: %v", err)
	}
	if expRes.DatasourceID != "ext-prom" || extPromAuth != "Bearer prom-secret" {
		t.Fatalf("got id=%s auth=%q", expRes.DatasourceID, extPromAuth)
	}

	// InvalidateDatasource must not break subsequent queries.
	svc.InvalidateDatasource("ext-prom")
	if _, err := svc.InstantQuery(context.Background(), InstantQueryRequest{DatasourceID: "ext-prom", Query: "up"}); err != nil {
		t.Fatalf("query after InvalidateDatasource failed: %v", err)
	}

	// Default logs routing -> ext-loki with X-Scope-OrgID.
	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(10 * time.Minute)
	lokiRes, err := svc.QueryRawLogs(context.Background(), RawLogsQueryRequest{Query: `{job="a"}`, Start: start, End: end})
	if err != nil {
		t.Fatalf("default QueryRawLogs failed: %v", err)
	}
	if lokiRes.DatasourceID != "ext-loki" || lokiRes.DatasourceType != domain.DatasourceTypeLoki || lokiOrgID != "noc-org" {
		t.Fatalf("unexpected loki routing: %+v org=%q", lokiRes, lokiOrgID)
	}

	// Explicit logs routing -> ext-vl.
	vlRes, err := svc.QueryRawLogs(context.Background(), RawLogsQueryRequest{DatasourceID: "ext-vl", Query: `*`, Start: start, End: end})
	if err != nil {
		t.Fatalf("explicit VL QueryRawLogs failed: %v", err)
	}
	if vlRes.DatasourceID != "ext-vl" || vlRes.Count != 1 || atomic.LoadInt32(&extVLHits) != 1 {
		t.Fatalf("unexpected VL routing: %+v hits=%d", vlRes, extVLHits)
	}

	// Kind mismatch returns ErrBadQuery.
	if _, err := svc.QueryRawLogs(context.Background(), RawLogsQueryRequest{DatasourceID: "ext-prom", Query: `*`, Start: start, End: end}); !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery on kind mismatch, got %v", err)
	}

	// Labels dispatches across Loki and VictoriaLogs properly.
	lokiLabels, err := svc.Labels(context.Background(), LabelsRequest{Kind: domain.DatasourceKindLogs})
	if err != nil || strings.Join(lokiLabels.Labels, ",") != "host" {
		t.Fatalf("loki Labels failed: %+v err=%v", lokiLabels, err)
	}
	vlLabels, err := svc.Labels(context.Background(), LabelsRequest{DatasourceID: "ext-vl", Kind: domain.DatasourceKindLogs})
	if err != nil || strings.Join(vlLabels.Labels, ",") != "severity" {
		t.Fatalf("vl Labels failed: %+v err=%v", vlLabels, err)
	}
}

func TestService_TestDraftDatasource_SSRFAndSecretReuse(t *testing.T) {
	t.Parallel()

	var lastAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:              "ext-1",
		UID:             "ext-prom",
		Name:            "Existing Ext",
		Kind:            domain.DatasourceKindMetrics,
		Type:            domain.DatasourceTypePrometheus,
		URL:             "http://10.50.0.1:9090",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:abc",
	}, domain.DatasourceAuthSecrets{BearerToken: "stored-secret-token"})
	repo.put(domain.MonitoringDatasource{
		ID:              "sys-1",
		UID:             domain.SystemDatasourceUIDVictoriaMetrics,
		Name:            "Bundled VM",
		Kind:            domain.DatasourceKindMetrics,
		Type:            domain.DatasourceTypeVictoriaMetrics,
		IsSystem:        true,
		IsDefault:       true,
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:sys",
	}, domain.DatasourceAuthSecrets{BearerToken: "sys-secret"})

	svc := NewService(repo, ServiceConfig{
		Resolver: staticResolver{
			"metrics.internal.lan": {netip.MustParseAddr("10.50.0.1")},
		},
		DialContext: routeDialer(map[string]string{
			"10.50.0.1:9090": srv.Listener.Addr().String(),
		}),
	})
	defer svc.Close()

	// ExternalDatasourceURLPolicy must block loopback and cloud metadata even if draft sets IsSystem=true.
	blockedURLs := []string{
		"http://127.0.0.1:8428",
		"http://localhost:8428",
		"http://[::1]:8428",
		"http://169.254.169.254",
		"http://metadata.google.internal",
	}
	for _, rawURL := range blockedURLs {
		t.Run("block "+rawURL, func(t *testing.T) {
			res, err := svc.TestDraftDatasource(context.Background(), DraftDatasourceTestInput{
				Datasource: domain.MonitoringDatasource{
					Name:     "evil",
					Kind:     domain.DatasourceKindMetrics,
					Type:     domain.DatasourceTypePrometheus,
					URL:      rawURL,
					IsSystem: true, // Must be ignored by TestDraftDatasource.
					AuthType: domain.DatasourceAuthNone,
				},
			})
			if err != nil {
				t.Fatalf("expected ConnectionTestBlocked result instead of error, got %v", err)
			}
			if res.OK || res.Status != ConnectionTestBlocked {
				t.Fatalf("URL %s: got %+v, want status=blocked", rawURL, res)
			}
		})
	}

	// Non-system datasource_id reuses stored secret on same-origin edits (e.g. path/timeout/tls_skip_verify).
	lastAuth = ""
	resReuse, err := svc.TestDraftDatasource(context.Background(), DraftDatasourceTestInput{
		DatasourceID: "ext-1",
		Datasource: domain.MonitoringDatasource{
			Name:           "draft-edit",
			Kind:           domain.DatasourceKindMetrics,
			Type:           domain.DatasourceTypePrometheus,
			URL:            "http://10.50.0.1:9090/prometheus",
			AuthType:       domain.DatasourceAuthBearer,
			TLSSkipVerify:  true,
			TimeoutSeconds: 30,
		},
	})
	if err != nil || !resReuse.OK || resReuse.Status != ConnectionTestOK {
		t.Fatalf("draft secret reuse failed: res=%+v err=%v", resReuse, err)
	}
	if lastAuth != "Bearer stored-secret-token" {
		t.Fatalf("expected reused Bearer token, got %q", lastAuth)
	}

	// Cross-host, cross-port, or scheme downgrade must NOT reuse stored secrets.
	repo.put(domain.MonitoringDatasource{
		ID:              "ext-https",
		UID:             "ext-prom-https",
		Name:            "Existing HTTPS Ext",
		Kind:            domain.DatasourceKindMetrics,
		Type:            domain.DatasourceTypePrometheus,
		URL:             "https://10.50.0.1:9090",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:https",
	}, domain.DatasourceAuthSecrets{BearerToken: "https-secret-token"})

	for _, tc := range []struct {
		name         string
		datasourceID string
		url          string
	}{
		{name: "cross-host", datasourceID: "ext-1", url: "http://metrics.internal.lan:9090"},
		{name: "cross-port", datasourceID: "ext-1", url: "http://10.50.0.1:9091"},
		{name: "https-to-http-downgrade", datasourceID: "ext-https", url: "http://10.50.0.1:9090"},
	} {
		t.Run("reject_origin_change_"+tc.name, func(t *testing.T) {
			lastAuth = ""
			_, err := svc.TestDraftDatasource(context.Background(), DraftDatasourceTestInput{
				DatasourceID: tc.datasourceID,
				Datasource: domain.MonitoringDatasource{
					Name:     "draft-exfil",
					Kind:     domain.DatasourceKindMetrics,
					Type:     domain.DatasourceTypePrometheus,
					URL:      tc.url,
					AuthType: domain.DatasourceAuthBearer,
				},
			})
			if !errors.Is(err, ErrBadQuery) {
				t.Fatalf("%s: got err=%v, want ErrBadQuery", tc.name, err)
			}
			if lastAuth != "" {
				t.Fatalf("%s: stored secret was sent upstream: %q", tc.name, lastAuth)
			}
		})
	}

	// ClearSecret prevents secret reuse.
	lastAuth = ""
	resClear, err := svc.TestDraftDatasource(context.Background(), DraftDatasourceTestInput{
		DatasourceID: "ext-1",
		ClearSecret:  true,
		Datasource: domain.MonitoringDatasource{
			Name:     "draft-clear",
			Kind:     domain.DatasourceKindMetrics,
			Type:     domain.DatasourceTypePrometheus,
			URL:      "http://10.50.0.1:9090",
			AuthType: domain.DatasourceAuthBearer,
		},
	})
	if err != nil || !resClear.OK {
		t.Fatalf("draft clear failed: res=%+v err=%v", resClear, err)
	}
	if lastAuth != "" {
		t.Fatalf("expected no Authorization header when ClearSecret=true, got %q", lastAuth)
	}

	// System datasource_id override must be rejected.
	_, err = svc.TestDraftDatasource(context.Background(), DraftDatasourceTestInput{
		DatasourceID: "sys-1",
		Datasource: domain.MonitoringDatasource{
			Name:     "attempt-sys-reuse",
			Kind:     domain.DatasourceKindMetrics,
			Type:     domain.DatasourceTypeVictoriaMetrics,
			URL:      "http://10.50.0.1:9090",
			AuthType: domain.DatasourceAuthBearer,
		},
	})
	if !errors.Is(err, domain.ErrMonitoringDatasourceSystemProtected) {
		t.Fatalf("got err=%v, want ErrMonitoringDatasourceSystemProtected", err)
	}
}

func TestService_NotConfiguredAndResolveStructuredVictoriaLogsClient(t *testing.T) {
	t.Parallel()

	vlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/select/logsql/field_names" {
			if r.Header.Get("Authorization") != "Bearer vl-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"values":[{"value":"severity"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer vlSrv.Close()

	// Nil repo -> ErrDatasourceNotConfigured.
	nilSvc := NewService(nil, ServiceConfig{})
	if _, err := nilSvc.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"}); !errors.Is(err, ErrDatasourceNotConfigured) {
		t.Fatalf("nil repo: got err=%v, want ErrDatasourceNotConfigured", err)
	}

	// Bundled system datasource with empty URL and empty fallback -> ErrDatasourceNotConfigured.
	emptyRepo := newFakeDatasourceRepo()
	emptyRepo.put(domain.MonitoringDatasource{
		ID:        "sys-vl",
		UID:       domain.SystemDatasourceUIDVictoriaLogs,
		Name:      "Bundled VL",
		Kind:      domain.DatasourceKindLogs,
		Type:      domain.DatasourceTypeVictoriaLogs,
		URL:       "",
		IsSystem:  true,
		IsDefault: true,
	}, domain.DatasourceAuthSecrets{})
	emptySvc := NewService(emptyRepo, ServiceConfig{BundledVictoriaLogsURL: ""})
	defer emptySvc.Close()

	if _, err := emptySvc.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query: "*",
		Start: time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		End:   time.Date(2026, 5, 1, 10, 5, 0, 0, time.UTC),
	}); !errors.Is(err, ErrDatasourceNotConfigured) {
		t.Fatalf("empty bundled URL: got err=%v, want ErrDatasourceNotConfigured", err)
	}
	if _, _, err := emptySvc.ResolveStructuredVictoriaLogsClient(context.Background(), ""); !errors.Is(err, ErrDatasourceNotConfigured) {
		t.Fatalf("ResolveStructuredVictoriaLogsClient empty URL: got err=%v, want ErrDatasourceNotConfigured", err)
	}

	// External VL resolves to authenticated *victorialogs.Client; Loki returns ErrBadQuery.
	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:              "ext-vl",
		Name:            "External VL",
		Kind:            domain.DatasourceKindLogs,
		Type:            domain.DatasourceTypeVictoriaLogs,
		URL:             "http://10.60.0.1:9428",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:vl",
	}, domain.DatasourceAuthSecrets{BearerToken: "vl-tok"})
	repo.put(domain.MonitoringDatasource{
		ID:        "ext-loki",
		Name:      "External Loki",
		Kind:      domain.DatasourceKindLogs,
		Type:      domain.DatasourceTypeLoki,
		URL:       "http://10.60.0.2:3100",
		IsDefault: true,
	}, domain.DatasourceAuthSecrets{})

	svc := NewService(repo, ServiceConfig{
		DialContext: routeDialer(map[string]string{
			"10.60.0.1:9428": vlSrv.Listener.Addr().String(),
		}),
	})
	defer svc.Close()

	vlClient, ds, err := svc.ResolveStructuredVictoriaLogsClient(context.Background(), "ext-vl")
	if err != nil || vlClient == nil || ds == nil || ds.ID != "ext-vl" {
		t.Fatalf("ResolveStructuredVictoriaLogsClient failed: client=%v ds=%+v err=%v", vlClient, ds, err)
	}

	lokiClient, lokiDS, err := svc.ResolveStructuredVictoriaLogsClient(context.Background(), "ext-loki")
	if lokiClient != nil || lokiDS == nil || lokiDS.Type != domain.DatasourceTypeLoki || !errors.Is(err, ErrBadQuery) {
		t.Fatalf("expected ErrBadQuery on Loki datasource, got client=%v ds=%+v err=%v", lokiClient, lokiDS, err)
	}
}

func TestService_ResolveStructuredVictoriaLogsClient_ExecutesFieldValuesWithAuth(t *testing.T) {
	t.Parallel()

	var gotAuth string
	vlSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/select/logsql/field_values" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"values":[{"value":"error","hits":4}]}`)
	}))
	defer vlSrv.Close()

	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:              "ext-vl",
		Name:            "External VL",
		Kind:            domain.DatasourceKindLogs,
		Type:            domain.DatasourceTypeVictoriaLogs,
		URL:             "http://10.60.0.5:9428",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: "theia:v1:vl",
	}, domain.DatasourceAuthSecrets{BearerToken: "vl-auth-ok"})

	svc := NewService(repo, ServiceConfig{
		DialContext: routeDialer(map[string]string{
			"10.60.0.5:9428": vlSrv.Listener.Addr().String(),
		}),
	})
	defer svc.Close()

	vlClient, _, err := svc.ResolveStructuredVictoriaLogsClient(context.Background(), "ext-vl")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	facets, err := vlClient.FieldValues(context.Background(), victorialogs.FieldValuesRequest{
		Filter: victorialogs.LogQueryFilter{SourceTypes: []string{victorialogs.SourceTypeSyslog}},
		Field:  "severity",
		Start:  time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC),
		End:    time.Date(2026, 5, 1, 10, 5, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("FieldValues failed: %v", err)
	}
	if gotAuth != "Bearer vl-auth-ok" || len(facets) != 1 || facets[0].Value != "error" || facets[0].Hits != 4 {
		t.Fatalf("unexpected auth=%q facets=%+v", gotAuth, facets)
	}
}

func TestService_RangeSeriesLabelValuesAndTestDatasourceByID(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/-/healthy", "/health", "/loki/api/v1/ready":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/status/buildinfo":
			_, _ = io.WriteString(w, `{"status":"success","data":{"version":"1.159.0"}}`)
		case "/api/v1/query_range":
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host":"r1"},"values":[[1700,"1"]]}]}}`)
		case "/api/v1/labels":
			_, _ = io.WriteString(w, `{"status":"success","data":["host"]}`)
		case "/api/v1/label/host/values":
			_, _ = io.WriteString(w, `{"status":"success","data":["r1"]}`)
		case "/api/v1/series":
			_, _ = io.WriteString(w, `{"status":"success","data":[{"__name__":"up","host":"r1"}]}`)
		case "/loki/api/v1/label/host/values":
			_, _ = io.WriteString(w, `{"status":"success","data":["edge-1"]}`)
		case "/select/logsql/field_values":
			_, _ = io.WriteString(w, `{"values":[{"value":"error"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:        "sys-vm",
		UID:       domain.SystemDatasourceUIDVictoriaMetrics,
		Name:      "Bundled VM",
		Kind:      domain.DatasourceKindMetrics,
		Type:      domain.DatasourceTypeVictoriaMetrics,
		IsSystem:  true,
		IsDefault: true,
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:   "ext-loki",
		Name: "Loki",
		Kind: domain.DatasourceKindLogs,
		Type: domain.DatasourceTypeLoki,
		URL:  "http://10.70.0.1:3100",
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:   "ext-vl",
		Name: "VL",
		Kind: domain.DatasourceKindLogs,
		Type: domain.DatasourceTypeVictoriaLogs,
		URL:  "http://10.70.0.2:9428",
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:   "empty-ext",
		Name: "Empty",
		Kind: domain.DatasourceKindMetrics,
		Type: domain.DatasourceTypePrometheus,
		URL:  "",
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:   "blocked-ext",
		Name: "Blocked",
		Kind: domain.DatasourceKindMetrics,
		Type: domain.DatasourceTypePrometheus,
		URL:  "http://127.0.0.1:9090",
	}, domain.DatasourceAuthSecrets{})

	svc := NewService(repo, ServiceConfig{
		BundledVictoriaMetricsURL: srv.URL,
		DialContext: routeDialer(map[string]string{
			"10.70.0.1:3100": srv.Listener.Addr().String(),
			"10.70.0.2:9428": srv.Listener.Addr().String(),
		}),
	})
	defer svc.Close()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)

	rng, err := svc.RangeQuery(context.Background(), RangeQueryRequest{Query: "up", Start: start, End: end})
	if err != nil || len(rng.Series) != 1 {
		t.Fatalf("RangeQuery failed: res=%+v err=%v", rng, err)
	}
	ser, err := svc.Series(context.Background(), SeriesRequest{Match: []string{"up"}})
	if err != nil || len(ser.Series) != 1 {
		t.Fatalf("Series failed: res=%+v err=%v", ser, err)
	}
	lbls, err := svc.Labels(context.Background(), LabelsRequest{Kind: domain.DatasourceKindMetrics})
	if err != nil || strings.Join(lbls.Labels, ",") != "host" {
		t.Fatalf("metrics Labels failed: res=%+v err=%v", lbls, err)
	}
	mVals, err := svc.LabelValues(context.Background(), LabelValuesRequest{Kind: domain.DatasourceKindMetrics, Label: "host"})
	if err != nil || strings.Join(mVals.Values, ",") != "r1" {
		t.Fatalf("metrics LabelValues failed: res=%+v err=%v", mVals, err)
	}
	lVals, err := svc.LabelValues(context.Background(), LabelValuesRequest{DatasourceID: "ext-loki", Kind: domain.DatasourceKindLogs, Label: "host"})
	if err != nil || strings.Join(lVals.Values, ",") != "edge-1" {
		t.Fatalf("loki LabelValues failed: res=%+v err=%v", lVals, err)
	}
	vlVals, err := svc.LabelValues(context.Background(), LabelValuesRequest{DatasourceID: "ext-vl", Kind: domain.DatasourceKindLogs, Label: "severity"})
	if err != nil || strings.Join(vlVals.Values, ",") != "error" {
		t.Fatalf("vl LabelValues failed: res=%+v err=%v", vlVals, err)
	}

	// TestDatasourceByID across ok, empty URL, and SSRF-blocked external URL.
	for _, tc := range []struct {
		id     string
		wantOK bool
		status ConnectionTestStatus
	}{
		{id: "sys-vm", wantOK: true, status: ConnectionTestOK},
		{id: "ext-loki", wantOK: true, status: ConnectionTestOK},
		{id: "ext-vl", wantOK: true, status: ConnectionTestOK},
		{id: "empty-ext", wantOK: false, status: ConnectionTestError},
		{id: "blocked-ext", wantOK: false, status: ConnectionTestBlocked},
	} {
		res, err := svc.TestDatasourceByID(context.Background(), tc.id)
		if err != nil || res.OK != tc.wantOK || res.Status != tc.status {
			t.Fatalf("TestDatasourceByID(%s): res=%+v err=%v, want ok=%v status=%s", tc.id, res, err, tc.wantOK, tc.status)
		}
	}

	// Transport error classification helpers.
	if !errors.Is(classifyTransportError(security.ErrBlockedHost), security.ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost preserved")
	}
	if !errors.Is(classifyTransportError(http.ErrUseLastResponse), ErrUpstreamRedirectBlocked) {
		t.Fatalf("expected ErrUpstreamRedirectBlocked")
	}
	if !errors.Is(classifyTransportError(context.DeadlineExceeded), ErrUpstreamTimeout) {
		t.Fatalf("expected ErrUpstreamTimeout")
	}
	if !errors.Is(classifyTransportError(context.Canceled), context.Canceled) {
		t.Fatalf("expected context.Canceled")
	}
	if !errors.Is(classifyTransportError(errors.New("conn reset")), ErrUpstreamFailed) {
		t.Fatalf("expected ErrUpstreamFailed")
	}
	if res := testResultFromTransportErr(security.ErrBlockedHost, time.Now()); res.Status != ConnectionTestBlocked {
		t.Fatalf("expected blocked, got %+v", res)
	}
	if res := testResultFromTransportErr(http.ErrUseLastResponse, time.Now()); res.Status != ConnectionTestError {
		t.Fatalf("expected error on redirect, got %+v", res)
	}
	if res := testResultFromTransportErr(context.DeadlineExceeded, time.Now()); res.Status != ConnectionTestTimeout {
		t.Fatalf("expected timeout, got %+v", res)
	}
	if res := testResultFromTransportErr(errors.New("dial refused"), time.Now()); res.Status != ConnectionTestUnreachable {
		t.Fatalf("expected unreachable, got %+v", res)
	}
}

func TestSanitizeErrorSnippet(t *testing.T) {
	t.Parallel()

	// Truncates on valid UTF-8 rune boundaries without splitting multi-byte runes.
	multiByte := strings.Repeat("é", 300)
	got := sanitizeErrorSnippet([]byte(multiByte))
	if !utf8.ValidString(got) {
		t.Fatalf("sanitized snippet is not valid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "...") || utf8.RuneCountInString(got) != 259 {
		t.Fatalf("unexpected truncated rune count=%d suffix=%v", utf8.RuneCountInString(got), strings.HasSuffix(got, "..."))
	}

	// Strips ASCII control characters and redacts Bearer/Basic credentials.
	raw := "upstream failed\x00\x07\r\nAuthorization: Bearer eyJsecret.token.123 and Basic dXNlcjpwYXNz"
	got = sanitizeErrorSnippet([]byte(raw))
	if strings.Contains(got, "\x00") || strings.Contains(got, "\x07") || strings.Contains(got, "\r") || strings.Contains(got, "\n") {
		t.Fatalf("control chars not stripped: %q", got)
	}
	if strings.Contains(got, "eyJsecret.token.123") || strings.Contains(got, "dXNlcjpwYXNz") {
		t.Fatalf("credentials leaked in snippet: %q", got)
	}
	if !strings.Contains(got, "Bearer [REDACTED]") || !strings.Contains(got, "Basic [REDACTED]") {
		t.Fatalf("expected Bearer/Basic redaction markers, got %q", got)
	}
}

func TestService_SystemVLGuardAndConcurrentPoolAccess(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/query":
			_, _ = io.WriteString(w, `{"status":"success","data":{"resultType":"vector","result":[]}}`)
		case "/select/logsql/query":
			_, _ = io.WriteString(w, `{"_time":"2026-05-01T10:01:00Z","_msg":"sys","source_type":"theia_backend"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	repo := newFakeDatasourceRepo()
	repo.put(domain.MonitoringDatasource{
		ID:        "sys-vl",
		UID:       domain.SystemDatasourceUIDVictoriaLogs,
		Name:      "Bundled VL",
		Kind:      domain.DatasourceKindLogs,
		Type:      domain.DatasourceTypeVictoriaLogs,
		URL:       srv.URL,
		IsSystem:  true,
		IsDefault: true,
	}, domain.DatasourceAuthSecrets{})
	repo.put(domain.MonitoringDatasource{
		ID:        "sys-vm",
		UID:       domain.SystemDatasourceUIDVictoriaMetrics,
		Name:      "Bundled VM",
		Kind:      domain.DatasourceKindMetrics,
		Type:      domain.DatasourceTypeVictoriaMetrics,
		URL:       srv.URL,
		IsSystem:  true,
		IsDefault: true,
	}, domain.DatasourceAuthSecrets{})

	svc := NewService(repo, ServiceConfig{PoolMaxEntries: 4})
	defer svc.Close()

	start := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	end := start.Add(5 * time.Minute)
	if _, err := svc.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:           `source_type:="theia_backend"`,
		Start:           start,
		End:             end,
		AllowSystemLogs: false,
	}); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied on bundled VL without permission, got %v", err)
	}
	res, err := svc.QueryRawLogs(context.Background(), RawLogsQueryRequest{
		Query:           `source_type:="theia_backend"`,
		Start:           start,
		End:             end,
		AllowSystemLogs: true,
	})
	if err != nil || res.Count != 1 {
		t.Fatalf("expected bundled VL query with permission to return 1 row, got res=%+v err=%v", res, err)
	}

	// Race test concurrent queries and invalidations.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if j%3 == 0 {
					svc.InvalidateDatasource("sys-vm")
				}
				if _, qErr := svc.InstantQuery(context.Background(), InstantQueryRequest{Query: "up"}); qErr != nil {
					t.Errorf("worker %d iter %d InstantQuery error: %v", id, j, qErr)
				}
			}
		}(i)
	}
	wg.Wait()
}
