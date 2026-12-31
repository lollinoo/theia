package api

// This file exercises MonitoringDatasourcesHandler CRUD, SSRF blocking, secret lifecycle,
// system datasource protection, legacy Prometheus hint deduplication, audit redaction, and
// connectivity test endpoints.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/monitoringquery"
)

type fakeM3IPResolver struct {
	mu    sync.RWMutex
	addrs map[string][]netip.Addr
}

func newFakeM3IPResolver() *fakeM3IPResolver {
	return &fakeM3IPResolver{addrs: make(map[string][]netip.Addr)}
}

func (r *fakeM3IPResolver) set(host string, ips ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	parsed := make([]netip.Addr, 0, len(ips))
	for _, raw := range ips {
		parsed = append(parsed, netip.MustParseAddr(raw))
	}
	r.addrs[strings.ToLower(host)] = parsed
}

func (r *fakeM3IPResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	ips, ok := r.addrs[strings.ToLower(host)]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	out := make([]netip.Addr, len(ips))
	copy(out, ips)
	return out, nil
}

// newM3DialRouter maps resolved synthetic public IPs to httptest.Server listener addresses
// so tests keep ExternalDatasourceURLPolicy active while dialing local mock servers.
type m3DialRouter struct {
	mu      sync.RWMutex
	targets map[string]string
}

func newM3DialRouter() *m3DialRouter {
	return &m3DialRouter{targets: make(map[string]string)}
}

func (d *m3DialRouter) bind(ip string, srv *httptest.Server) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.targets[ip] = srv.Listener.Addr().String()
}

func (d *m3DialRouter) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err == nil {
		d.mu.RLock()
		target, ok := d.targets[host]
		d.mu.RUnlock()
		if ok {
			addr = target
		}
	}
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, addr)
}

func encryptFakeDatasourceSecret(s domain.DatasourceAuthSecrets) (string, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return "enc:" + base64.RawStdEncoding.EncodeToString(raw), nil
}

func decryptFakeDatasourceSecret(ciphertext string) (domain.DatasourceAuthSecrets, error) {
	if !strings.HasPrefix(ciphertext, "enc:") {
		return domain.DatasourceAuthSecrets{}, errors.New("invalid fake ciphertext")
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(ciphertext, "enc:"))
	if err != nil {
		return domain.DatasourceAuthSecrets{}, err
	}
	var secrets domain.DatasourceAuthSecrets
	if err := json.Unmarshal(raw, &secrets); err != nil {
		return domain.DatasourceAuthSecrets{}, err
	}
	return secrets, nil
}

type fakeMonitoringDatasourceRepo struct {
	mu              sync.Mutex
	items           map[string]domain.MonitoringDatasource
	order           []string
	setDefaultCalls []string
	deleteCalls     []string
}

func newFakeMonitoringDatasourceRepo(initial ...domain.MonitoringDatasource) *fakeMonitoringDatasourceRepo {
	r := &fakeMonitoringDatasourceRepo{items: make(map[string]domain.MonitoringDatasource)}
	for _, ds := range initial {
		r.seed(ds)
	}
	return r
}

func (r *fakeMonitoringDatasourceRepo) seed(ds domain.MonitoringDatasource) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ds.ID == "" {
		ds.ID = uuid.NewString()
	}
	if ds.UID == "" {
		ds.UID = "ds-" + ds.ID[:8]
	}
	if ds.CustomHeaderNames == nil {
		ds.CustomHeaderNames = []string{}
	}
	if ds.TimeoutSeconds == 0 {
		ds.TimeoutSeconds = domain.DatasourceDefaultTimeoutSeconds
	}
	if ds.CreatedAt.IsZero() {
		ds.CreatedAt = time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
		ds.UpdatedAt = ds.CreatedAt
	}
	r.items[ds.ID] = ds
	r.order = append(r.order, ds.ID)
}

func (r *fakeMonitoringDatasourceRepo) List(_ context.Context, kind domain.DatasourceKind) ([]domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.MonitoringDatasource, 0, len(r.order))
	for _, id := range r.order {
		ds, ok := r.items[id]
		if !ok {
			continue
		}
		if kind != "" && ds.Kind != kind {
			continue
		}
		out = append(out, cloneDS(ds))
	}
	return out, nil
}

func (r *fakeMonitoringDatasourceRepo) GetByID(_ context.Context, id string) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, ok := r.items[id]
	if !ok {
		return nil, domain.ErrMonitoringDatasourceNotFound
	}
	cp := cloneDS(ds)
	return &cp, nil
}

func (r *fakeMonitoringDatasourceRepo) GetByUID(_ context.Context, uid string) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ds := range r.items {
		if ds.UID == uid {
			cp := cloneDS(ds)
			return &cp, nil
		}
	}
	return nil, domain.ErrMonitoringDatasourceNotFound
}

func (r *fakeMonitoringDatasourceRepo) GetDefaultByKind(_ context.Context, kind domain.DatasourceKind) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range r.order {
		ds, ok := r.items[id]
		if ok && ds.Kind == kind && ds.IsDefault {
			cp := cloneDS(ds)
			return &cp, nil
		}
	}
	return nil, domain.ErrMonitoringDatasourceNotFound
}

func (r *fakeMonitoringDatasourceRepo) Create(_ context.Context, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds := cloneDS(input.Datasource)
	if ds.ID == "" {
		ds.ID = uuid.NewString()
	}
	if ds.UID == "" {
		ds.UID = "ds-" + strings.ReplaceAll(ds.ID, "-", "")[:12]
	}
	for _, existing := range r.items {
		if strings.EqualFold(existing.Name, ds.Name) || strings.EqualFold(existing.UID, ds.UID) {
			return nil, domain.ErrMonitoringDatasourceConflict
		}
	}
	if ds.AuthType != domain.DatasourceAuthNone && input.Secrets != nil && !input.Secrets.IsEmpty() {
		norm, names, err := input.Secrets.NormalizeAndValidate(ds.AuthType)
		if err != nil {
			return nil, err
		}
		enc, err := encryptFakeDatasourceSecret(norm)
		if err != nil {
			return nil, err
		}
		ds.EncryptedSecret = enc
		ds.CustomHeaderNames = names
	} else {
		ds.CustomHeaderNames = []string{}
	}
	if ds.IsDefault {
		for id, existing := range r.items {
			if existing.Kind == ds.Kind && existing.IsDefault {
				existing.IsDefault = false
				r.items[id] = existing
			}
		}
	}
	now := time.Now().UTC()
	ds.CreatedAt = now
	ds.UpdatedAt = now
	r.items[ds.ID] = ds
	r.order = append(r.order, ds.ID)
	cp := cloneDS(ds)
	return &cp, nil
}

func (r *fakeMonitoringDatasourceRepo) Update(_ context.Context, id string, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok {
		return nil, domain.ErrMonitoringDatasourceNotFound
	}
	if existing.IsSystem {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	ds := cloneDS(input.Datasource)
	ds.ID = existing.ID
	ds.IsSystem = false
	ds.CreatedAt = existing.CreatedAt
	ds.UpdatedAt = time.Now().UTC()
	for otherID, other := range r.items {
		if otherID == id {
			continue
		}
		if strings.EqualFold(other.Name, ds.Name) || strings.EqualFold(other.UID, ds.UID) {
			return nil, domain.ErrMonitoringDatasourceConflict
		}
	}
	switch {
	case input.ClearSecret || ds.AuthType == domain.DatasourceAuthNone:
		ds.EncryptedSecret = ""
		ds.CustomHeaderNames = []string{}
	case input.Secrets != nil && !input.Secrets.IsEmpty():
		norm, names, err := input.Secrets.NormalizeAndValidate(ds.AuthType)
		if err != nil {
			return nil, err
		}
		enc, err := encryptFakeDatasourceSecret(norm)
		if err != nil {
			return nil, err
		}
		ds.EncryptedSecret = enc
		ds.CustomHeaderNames = names
	default:
		ds.EncryptedSecret = existing.EncryptedSecret
		ds.CustomHeaderNames = append([]string{}, existing.CustomHeaderNames...)
	}
	if ds.IsDefault {
		for otherID, other := range r.items {
			if otherID != id && other.Kind == ds.Kind && other.IsDefault {
				other.IsDefault = false
				r.items[otherID] = other
			}
		}
	}
	r.items[id] = ds
	cp := cloneDS(ds)
	return &cp, nil
}

func (r *fakeMonitoringDatasourceRepo) SetDefault(_ context.Context, id string) (*domain.MonitoringDatasource, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target, ok := r.items[id]
	if !ok {
		return nil, domain.ErrMonitoringDatasourceNotFound
	}
	r.setDefaultCalls = append(r.setDefaultCalls, id)
	for otherID, other := range r.items {
		if other.Kind == target.Kind && other.IsDefault {
			other.IsDefault = false
			r.items[otherID] = other
		}
	}
	target.IsDefault = true
	target.UpdatedAt = time.Now().UTC()
	r.items[id] = target
	cp := cloneDS(target)
	return &cp, nil
}

func (r *fakeMonitoringDatasourceRepo) Delete(_ context.Context, id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	existing, ok := r.items[id]
	if !ok {
		return domain.ErrMonitoringDatasourceNotFound
	}
	if existing.IsSystem {
		return domain.ErrMonitoringDatasourceSystemProtected
	}
	r.deleteCalls = append(r.deleteCalls, id)
	delete(r.items, id)
	return nil
}

func (r *fakeMonitoringDatasourceRepo) EnsureSystemDatasources(context.Context, string, string) error {
	return nil
}

func (r *fakeMonitoringDatasourceRepo) DecryptSecrets(_ context.Context, ds *domain.MonitoringDatasource) (domain.DatasourceAuthSecrets, error) {
	if ds == nil || strings.TrimSpace(ds.EncryptedSecret) == "" {
		return domain.DatasourceAuthSecrets{}, nil
	}
	return decryptFakeDatasourceSecret(ds.EncryptedSecret)
}

func (r *fakeMonitoringDatasourceRepo) raw(id string) (domain.MonitoringDatasource, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ds, ok := r.items[id]
	return cloneDS(ds), ok
}

func cloneDS(ds domain.MonitoringDatasource) domain.MonitoringDatasource {
	cp := ds
	if ds.CustomHeaderNames != nil {
		cp.CustomHeaderNames = append([]string{}, ds.CustomHeaderNames...)
	}
	if ds.CreatedBy != nil {
		v := *ds.CreatedBy
		cp.CreatedBy = &v
	}
	return cp
}

func assertNoSecretLeak(t *testing.T, label, payload string, secrets ...string) {
	t.Helper()
	for _, forbidden := range append([]string{"encrypted_secret", "enc:"}, secrets...) {
		if forbidden != "" && strings.Contains(payload, forbidden) {
			t.Fatalf("%s leaked %q in payload: %s", label, forbidden, payload)
		}
	}
}

func TestMonitoringDatasourcesListLegacyHintFilterAndRedaction(t *testing.T) {
	secretPlain := "ultra-secret-bearer-token"
	secretCipher, err := encryptFakeDatasourceSecret(domain.DatasourceAuthSecrets{BearerToken: secretPlain})
	if err != nil {
		t.Fatalf("encrypt secret: %v", err)
	}

	metricsSys := domain.MonitoringDatasource{
		ID:        "sys-vm",
		UID:       domain.SystemDatasourceUIDVictoriaMetrics,
		Name:      domain.SystemDatasourceNameVictoriaMetrics,
		Kind:      domain.DatasourceKindMetrics,
		Type:      domain.DatasourceTypeVictoriaMetrics,
		URL:       "http://127.0.0.1:8428",
		IsSystem:  true,
		IsDefault: true,
		AuthType:  domain.DatasourceAuthNone,
	}
	logsExt := domain.MonitoringDatasource{
		ID:              "ext-loki",
		UID:             "ext-loki",
		Name:            "External Loki",
		Kind:            domain.DatasourceKindLogs,
		Type:            domain.DatasourceTypeLoki,
		URL:             "https://loki.example.test",
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: secretCipher,
		Extra:           domain.DatasourceExtraConfig{OrgID: "tenant-a"},
	}

	settingsRepo := newMockSettingsRepo()
	settingsRepo.settings[domain.SettingPrometheusURL] = "https://Prom.Example.Test:9090/"
	repo := newFakeMonitoringDatasourceRepo(metricsSys, logsExt)
	h := NewMonitoringDatasourcesHandler(repo, nil, settingsRepo, nil)

	// Without a matching external prometheus datasource, legacy_prometheus_url is returned trimmed.
	rec := httptest.NewRecorder()
	h.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecretLeak(t, "list response", rec.Body.String(), secretPlain, secretCipher)
	var listResp MonitoringDatasourceListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(listResp.Items) != 2 {
		t.Fatalf("items len = %d, want 2", len(listResp.Items))
	}
	if listResp.LegacyPrometheusURL != "https://Prom.Example.Test:9090" {
		t.Fatalf("legacy_prometheus_url = %q, want https://Prom.Example.Test:9090", listResp.LegacyPrometheusURL)
	}
	if !listResp.Items[1].HasSecret || !listResp.Items[1].Configured || listResp.Items[1].Extra.OrgID != "tenant-a" {
		t.Fatalf("unexpected logs item public view: %+v", listResp.Items[1])
	}

	// ?kind=logs filters items and omits legacy_prometheus_url.
	rec = httptest.NewRecorder()
	h.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources?kind=logs", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("logs filter status = %d, want 200", rec.Code)
	}
	listResp = MonitoringDatasourceListResponse{}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("decode logs list: %v", err)
	}
	if len(listResp.Items) != 1 || listResp.Items[0].ID != "ext-loki" || listResp.LegacyPrometheusURL != "" {
		t.Fatalf("logs filter resp = %+v", listResp)
	}

	// Invalid ?kind returns 400 invalid_request.
	rec = httptest.NewRecorder()
	h.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources?kind=traces", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("invalid kind status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Adding a matching external prometheus datasource suppresses legacy_prometheus_url (case/slash normalized).
	repo.seed(domain.MonitoringDatasource{
		ID:       "ext-prom",
		UID:      "ext-prom",
		Name:     "Legacy Prom",
		Kind:     domain.DatasourceKindMetrics,
		Type:     domain.DatasourceTypePrometheus,
		URL:      "https://prom.example.test:9090",
		AuthType: domain.DatasourceAuthNone,
	})
	rec = httptest.NewRecorder()
	h.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources?kind=metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("metrics list status = %d, want 200", rec.Code)
	}
	if strings.Contains(rec.Body.String(), "legacy_prometheus_url") {
		t.Fatalf("expected legacy_prometheus_url omitted once matching datasource exists; body=%s", rec.Body.String())
	}

	// Get by UID returns safe projection; missing ID returns 404.
	rec = httptest.NewRecorder()
	h.HandleGet(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources/ext-loki", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("get status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecretLeak(t, "get response", rec.Body.String(), secretPlain, secretCipher)

	rec = httptest.NewRecorder()
	h.HandleGet(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources/does-not-exist", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "datasource_not_found") {
		t.Fatalf("missing get status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestMonitoringDatasourcesCreateValidationSSRFConflictAndAudit(t *testing.T) {
	repo := newFakeMonitoringDatasourceRepo()
	auditRepo := &fakeSyslogAuditLogRepo{}
	h := NewMonitoringDatasourcesHandler(repo, nil, newMockSettingsRepo(), auditRepo)
	actor := testAPIUser("admin", false, domain.PermissionDatasourcesManage)

	// Happy path create with custom header auth records audit without secret values.
	headerSecret := "hdr-secret-value-98765"
	createBody := `{
		"name":"Edge Prometheus",
		"kind":"metrics",
		"type":"prometheus",
		"url":"https://prom.example.test:9090/",
		"auth_type":"header",
		"secrets":{"custom_headers":{"X-API-Key":"` + headerSecret + `"}}
	}`
	req := withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources", strings.NewReader(createBody)), actor)
	rec := httptest.NewRecorder()
	h.HandleCreate(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	assertNoSecretLeak(t, "create response", rec.Body.String(), headerSecret)
	var created domain.DatasourcePublicView
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create: %v", err)
	}
	if !created.HasSecret || !sameStringSlice(created.CustomHeaderNames, []string{"X-API-Key"}) || created.URL != "https://prom.example.test:9090" {
		t.Fatalf("created view = %+v", created)
	}
	if created.CreatedBy == nil || *created.CreatedBy != actor.User.User.ID.String() {
		t.Fatalf("created_by = %v, want %s", created.CreatedBy, actor.User.User.ID)
	}

	rawCreated, _ := repo.raw(created.ID)
	logs := auditRepo.list()
	if len(logs) != 1 || logs[0].Action != "monitoring.datasource_created" || logs[0].ResourceID != created.ID {
		t.Fatalf("audit logs = %+v", logs)
	}
	assertNoSecretLeak(t, "create audit log", logs[0].MetadataJSON, headerSecret, rawCreated.EncryptedSecret)

	// Duplicate name returns 409 datasource_conflict.
	dupBody := `{"name":"edge prometheus","kind":"metrics","type":"prometheus","url":"https://other.example.test","auth_type":"none"}`
	req = withAuthenticatedRequest(httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources", strings.NewReader(dupBody)), actor)
	rec = httptest.NewRecorder()
	h.HandleCreate(rec, req)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "datasource_conflict") {
		t.Fatalf("duplicate status=%d body=%s", rec.Code, rec.Body.String())
	}

	// SSRF loopback and metadata addresses are blocked with 400 blocked_host.
	for _, blockedURL := range []string{
		"http://127.0.0.1:9090",
		"http://localhost:9090",
		"http://[::1]:9090",
		"http://169.254.169.254/latest/meta-data",
		"http://metadata.google.internal",
	} {
		t.Run("ssrf_"+blockedURL, func(t *testing.T) {
			body := `{"name":"SSRF Test","kind":"metrics","type":"prometheus","url":"` + blockedURL + `","auth_type":"none"}`
			rec := httptest.NewRecorder()
			h.HandleCreate(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources", strings.NewReader(body)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"blocked_host"`) {
				t.Fatalf("url=%s status=%d body=%s", blockedURL, rec.Code, rec.Body.String())
			}
		})
	}

	// Invalid auth and URL inputs return 400.
	invalidCases := []struct {
		name string
		body string
	}{
		{"ftp_scheme", `{"name":"FTP","kind":"metrics","type":"prometheus","url":"ftp://prom.example.test","auth_type":"none"}`},
		{"query_in_url", `{"name":"Query","kind":"metrics","type":"prometheus","url":"https://prom.example.test?token=abc","auth_type":"none"}`},
		{"missing_bearer_secret", `{"name":"NoToken","kind":"metrics","type":"prometheus","url":"https://prom.example.test","auth_type":"bearer"}`},
		{"forbidden_header", `{"name":"BadHdr","kind":"metrics","type":"prometheus","url":"https://prom.example.test","auth_type":"header","secrets":{"custom_headers":{"Host":"evil.example"}}}`},
		{"org_id_on_prometheus", `{"name":"BadOrg","kind":"metrics","type":"prometheus","url":"https://prom.example.test","auth_type":"none","extra":{"org_id":"t1"}}`},
		{"kind_type_mismatch", `{"name":"Mismatch","kind":"metrics","type":"loki","url":"https://loki.example.test","auth_type":"none"}`},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleCreate(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources", strings.NewReader(tc.body)))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s status=%d, want 400; body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestMonitoringDatasourcesUpdateSecretLifecycleAndSystemProtection(t *testing.T) {
	oldSecret := "old-bearer-secret-111"
	newSecret := "new-bearer-secret-222"
	oldCipher, err := encryptFakeDatasourceSecret(domain.DatasourceAuthSecrets{BearerToken: oldSecret})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	sysVM := domain.MonitoringDatasource{
		ID:        "sys-vm",
		UID:       domain.SystemDatasourceUIDVictoriaMetrics,
		Name:      domain.SystemDatasourceNameVictoriaMetrics,
		Kind:      domain.DatasourceKindMetrics,
		Type:      domain.DatasourceTypeVictoriaMetrics,
		URL:       "http://127.0.0.1:8428",
		IsSystem:  true,
		IsDefault: false,
		AuthType:  domain.DatasourceAuthNone,
	}
	extProm := domain.MonitoringDatasource{
		ID:              "ext-prom",
		UID:             "ext-prom",
		Name:            "External Prom",
		Kind:            domain.DatasourceKindMetrics,
		Type:            domain.DatasourceTypePrometheus,
		URL:             "https://prom.example.test:9090",
		IsSystem:        false,
		IsDefault:       true,
		AuthType:        domain.DatasourceAuthBearer,
		EncryptedSecret: oldCipher,
	}

	repo := newFakeMonitoringDatasourceRepo(sysVM, extProm)
	auditRepo := &fakeSyslogAuditLogRepo{}
	svc := monitoringquery.NewService(repo, monitoringquery.ServiceConfig{})
	defer svc.Close()
	h := NewMonitoringDatasourcesHandler(repo, svc, newMockSettingsRepo(), auditRepo)
	actor := testAPIUser("admin", false, domain.PermissionDatasourcesManage)

	// 1. Update name and same-origin path/timeout/tls_skip_verify while omitting secrets preserves existing secret.
	rec := httptest.NewRecorder()
	req := withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"name":"External Prom Renamed","url":"https://prom.example.test:9090/prom","timeout_seconds":25,"tls_skip_verify":true}`)),
		actor,
	)
	h.HandleUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("preserve update status=%d body=%s", rec.Code, rec.Body.String())
	}
	afterPreserve, _ := repo.raw("ext-prom")
	if afterPreserve.EncryptedSecret != oldCipher || afterPreserve.Name != "External Prom Renamed" || afterPreserve.URL != "https://prom.example.test:9090/prom" {
		t.Fatalf("secret not preserved or name/url not updated: %+v", afterPreserve)
	}
	assertNoSecretLeak(t, "preserve response", rec.Body.String(), oldSecret, oldCipher)

	// 1b. Changing origin (host, port, or https->http downgrade) without re-entering secrets is rejected.
	for _, tc := range []struct {
		name string
		url  string
	}{
		{"cross_host", "https://attacker.example.test:9090/prom"},
		{"cross_port", "https://prom.example.test:9091/prom"},
		{"scheme_downgrade", "http://prom.example.test:9090/prom"},
	} {
		t.Run("update_reject_origin_change_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			body := `{"url":"` + tc.url + `"}`
			req := withAuthenticatedRequest(
				httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(body)),
				actor,
			)
			h.HandleUpdate(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
				t.Fatalf("%s status=%d body=%s, want 400 invalid_request", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// 2. Replace secret rotates ciphertext and omits plaintext/ciphertext from response & audit.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"secrets":{"bearer_token":"`+newSecret+`"}}`)),
		actor,
	)
	h.HandleUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("rotate secret status=%d body=%s", rec.Code, rec.Body.String())
	}
	afterRotate, _ := repo.raw("ext-prom")
	dec, _ := decryptFakeDatasourceSecret(afterRotate.EncryptedSecret)
	if dec.BearerToken != newSecret || afterRotate.EncryptedSecret == oldCipher {
		t.Fatalf("secret not rotated: %+v", dec)
	}
	assertNoSecretLeak(t, "rotate response", rec.Body.String(), oldSecret, newSecret, oldCipher, afterRotate.EncryptedSecret)

	// 3. clear_secret=true removes stored secret and returns has_secret=false.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"clear_secret":true}`)),
		actor,
	)
	h.HandleUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("clear_secret status=%d body=%s", rec.Code, rec.Body.String())
	}
	var clearedView domain.DatasourcePublicView
	if err := json.Unmarshal(rec.Body.Bytes(), &clearedView); err != nil {
		t.Fatalf("decode cleared: %v", err)
	}
	if clearedView.HasSecret {
		t.Fatalf("expected has_secret=false after clear_secret=true")
	}

	// 4. SSRF block on URL update.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"url":"http://127.0.0.1:9090"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"blocked_host"`) {
		t.Fatalf("ssrf update status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 5. Reject unsetting active default directly on external datasource.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"is_default":false}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("unset external default status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Reject changing kind or switching auth_type without secrets.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"kind":"logs"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("change kind status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/ext-prom", strings.NewReader(`{"auth_type":"basic","basic_username":"ops"}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_request") {
		t.Fatalf("auth_type without secret status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 7. System datasource rejects structural mutations with 400 system_datasource_protected.
	for _, tc := range []struct {
		name string
		body string
	}{
		{"name", `{"name":"Renamed"}`},
		{"url", `{"url":"https://evil.example.test"}`},
		{"type", `{"type":"prometheus"}`},
		{"auth_type", `{"auth_type":"bearer"}`},
		{"tls", `{"tls_skip_verify":true}`},
		{"timeout", `{"timeout_seconds":30}`},
		{"clear_secret", `{"clear_secret":true}`},
	} {
		t.Run("system_reject_"+tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/sys-vm", strings.NewReader(tc.body)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"system_datasource_protected"`) {
				t.Fatalf("%s status=%d body=%s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}

	// 8. System datasource allows { is_default: true } via SetDefault.
	rec = httptest.NewRecorder()
	req = withAuthenticatedRequest(
		httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/sys-vm", strings.NewReader(`{"is_default":true}`)),
		actor,
	)
	h.HandleUpdate(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("system set default status=%d body=%s", rec.Code, rec.Body.String())
	}
	sysAfter, _ := repo.raw("sys-vm")
	if !sysAfter.IsDefault || len(repo.setDefaultCalls) != 1 || repo.setDefaultCalls[0] != "sys-vm" {
		t.Fatalf("system default not set via SetDefault: ds=%+v calls=%v", sysAfter, repo.setDefaultCalls)
	}

	// 9. System datasource rejects unsetting active default with 400 system_datasource_protected.
	rec = httptest.NewRecorder()
	h.HandleUpdate(rec, httptest.NewRequest(http.MethodPut, "/api/v1/monitoring/datasources/sys-vm", strings.NewReader(`{"is_default":false}`)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"system_datasource_protected"`) {
		t.Fatalf("system unset default status=%d body=%s", rec.Code, rec.Body.String())
	}

	for _, entry := range auditRepo.list() {
		assertNoSecretLeak(t, "update audit log", entry.MetadataJSON, oldSecret, newSecret, oldCipher, afterRotate.EncryptedSecret)
	}
}

func TestMonitoringDatasourcesDelete(t *testing.T) {
	sysVM := domain.MonitoringDatasource{
		ID:       "sys-vm",
		UID:      domain.SystemDatasourceUIDVictoriaMetrics,
		Name:     domain.SystemDatasourceNameVictoriaMetrics,
		Kind:     domain.DatasourceKindMetrics,
		Type:     domain.DatasourceTypeVictoriaMetrics,
		URL:      "http://127.0.0.1:8428",
		IsSystem: true,
	}
	extProm := domain.MonitoringDatasource{
		ID:       "ext-prom",
		UID:      "ext-prom",
		Name:     "External Prom",
		Kind:     domain.DatasourceKindMetrics,
		Type:     domain.DatasourceTypePrometheus,
		URL:      "https://prom.example.test:9090",
		AuthType: domain.DatasourceAuthNone,
	}
	repo := newFakeMonitoringDatasourceRepo(sysVM, extProm)
	auditRepo := &fakeSyslogAuditLogRepo{}
	svc := monitoringquery.NewService(repo, monitoringquery.ServiceConfig{})
	defer svc.Close()
	h := NewMonitoringDatasourcesHandler(repo, svc, nil, auditRepo)
	actor := testAPIUser("admin", false, domain.PermissionDatasourcesManage)

	// Deleting system datasource returns 400 system_datasource_protected without deleting or auditing.
	rec := httptest.NewRecorder()
	h.HandleDelete(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/datasources/sys-vm", nil))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"system_datasource_protected"`) {
		t.Fatalf("delete system status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(repo.deleteCalls) != 0 || len(auditRepo.list()) != 0 {
		t.Fatalf("system delete had side effects: deletes=%v audits=%v", repo.deleteCalls, auditRepo.list())
	}

	// Deleting missing datasource returns 404.
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/datasources/missing", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"datasource_not_found"`) {
		t.Fatalf("delete missing status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Deleting external datasource returns 204 and records audit log.
	rec = httptest.NewRecorder()
	h.HandleDelete(rec, withAuthenticatedRequest(httptest.NewRequest(http.MethodDelete, "/api/v1/monitoring/datasources/ext-prom", nil), actor))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete external status=%d, want 204; body=%s", rec.Code, rec.Body.String())
	}
	if _, ok := repo.raw("ext-prom"); ok {
		t.Fatal("external datasource was not deleted from repo")
	}
	logs := auditRepo.list()
	if len(logs) != 1 || logs[0].Action != "monitoring.datasource_deleted" || logs[0].ResourceID != "ext-prom" {
		t.Fatalf("delete audit logs = %+v", logs)
	}
}

func TestMonitoringDatasourcesTestDraftAndByID(t *testing.T) {
	var (
		mu         sync.Mutex
		lastAuth   string
		force401   bool
	)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastAuth = r.Header.Get("Authorization")
		unauthorized := force401
		mu.Unlock()
		if unauthorized {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/-/healthy":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK"))
		case "/api/v1/status/buildinfo":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"success","data":{"version":"2.53.0"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(upstream.Close)

	resolver := newFakeM3IPResolver()
	resolver.set("prom.example.test", "203.0.113.10")
	dialer := newM3DialRouter()
	dialer.bind("203.0.113.10", upstream)

	savedToken := "stored-reuse-token-777"
	savedCipher, err := encryptFakeDatasourceSecret(domain.DatasourceAuthSecrets{BearerToken: savedToken})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	repo := newFakeMonitoringDatasourceRepo(
		domain.MonitoringDatasource{
			ID:       "sys-vm",
			UID:      domain.SystemDatasourceUIDVictoriaMetrics,
			Name:     domain.SystemDatasourceNameVictoriaMetrics,
			Kind:     domain.DatasourceKindMetrics,
			Type:     domain.DatasourceTypeVictoriaMetrics,
			URL:      "http://127.0.0.1:8428",
			IsSystem: true,
			AuthType: domain.DatasourceAuthNone,
		},
		domain.MonitoringDatasource{
			ID:              "ext-prom",
			UID:             "ext-prom",
			Name:            "External Prom",
			Kind:            domain.DatasourceKindMetrics,
			Type:            domain.DatasourceTypePrometheus,
			URL:             "http://prom.example.test:9090",
			IsSystem:        false,
			AuthType:        domain.DatasourceAuthBearer,
			EncryptedSecret: savedCipher,
		},
	)
	svc := monitoringquery.NewService(repo, monitoringquery.ServiceConfig{
		Resolver:    resolver,
		DialContext: dialer.dialContext,
	})
	defer svc.Close()
	h := NewMonitoringDatasourcesHandler(repo, svc, nil, nil)

	// Draft test blocks loopback and metadata via ExternalDatasourceURLPolicy.
	for _, blocked := range []string{"http://127.0.0.1:9090", "http://169.254.169.254"} {
		body := `{"kind":"metrics","type":"prometheus","url":"` + blocked + `","auth_type":"none"}`
		rec := httptest.NewRecorder()
		h.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(body)))
		if rec.Code != http.StatusOK {
			t.Fatalf("draft ssrf status=%d, want 200; body=%s", rec.Code, rec.Body.String())
		}
		var res monitoringquery.ConnectionTestResult
		if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
			t.Fatalf("decode draft ssrf: %v", err)
		}
		if res.OK || res.Status != monitoringquery.ConnectionTestBlocked {
			t.Fatalf("draft ssrf result = %+v, want blocked", res)
		}
	}

	// Draft test with non-system datasource_id reuses stored secret when secrets omitted.
	mu.Lock()
	lastAuth = ""
	mu.Unlock()
	draftReuse := `{"datasource_id":"ext-prom","kind":"metrics","type":"prometheus","url":"http://prom.example.test:9090","auth_type":"bearer"}`
	rec := httptest.NewRecorder()
	h.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(draftReuse)))
	if rec.Code != http.StatusOK {
		t.Fatalf("draft reuse status=%d body=%s", rec.Code, rec.Body.String())
	}
	var reuseRes monitoringquery.ConnectionTestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &reuseRes); err != nil {
		t.Fatalf("decode draft reuse: %v", err)
	}
	if !reuseRes.OK || reuseRes.Status != monitoringquery.ConnectionTestOK || reuseRes.Version != "2.53.0" {
		t.Fatalf("draft reuse result = %+v", reuseRes)
	}
	mu.Lock()
	gotAuth := lastAuth
	mu.Unlock()
	if gotAuth != "Bearer "+savedToken {
		t.Fatalf("upstream Authorization = %q, want Bearer stored token", gotAuth)
	}

	// Draft test with clear_secret=true does NOT send stored secret.
	mu.Lock()
	lastAuth = ""
	mu.Unlock()
	draftCleared := `{"datasource_id":"ext-prom","kind":"metrics","type":"prometheus","url":"http://prom.example.test:9090","auth_type":"bearer","clear_secret":true}`
	rec = httptest.NewRecorder()
	h.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(draftCleared)))
	mu.Lock()
	gotAuth = lastAuth
	mu.Unlock()
	if gotAuth != "" {
		t.Fatalf("upstream Authorization with clear_secret = %q, want empty", gotAuth)
	}

	// Draft test rejects cross-host or scheme change when reusing stored secret with 400 invalid_request.
	for _, tc := range []struct {
		name string
		url  string
	}{
		{"cross_host", "http://other.example.test:9090"},
		{"cross_port", "http://prom.example.test:9091"},
		{"scheme_change", "https://prom.example.test:9090"},
	} {
		t.Run("draft_reject_origin_change_"+tc.name, func(t *testing.T) {
			mu.Lock()
			lastAuth = ""
			mu.Unlock()
			body := `{"datasource_id":"ext-prom","kind":"metrics","type":"prometheus","url":"` + tc.url + `","auth_type":"bearer"}`
			rec := httptest.NewRecorder()
			h.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(body)))
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) {
				t.Fatalf("%s status=%d body=%s, want 400 invalid_request", tc.name, rec.Code, rec.Body.String())
			}
			mu.Lock()
			leaked := lastAuth
			mu.Unlock()
			if leaked != "" {
				t.Fatalf("%s leaked Authorization header: %q", tc.name, leaked)
			}
		})
	}

	// Draft test rejects system datasource_id with 400 system_datasource_protected.
	draftSys := `{"datasource_id":"sys-vm","kind":"metrics","type":"victoriametrics","url":"http://prom.example.test:9090","auth_type":"bearer"}`
	rec = httptest.NewRecorder()
	h.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(draftSys)))
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"system_datasource_protected"`) {
		t.Fatalf("draft system id status=%d body=%s", rec.Code, rec.Body.String())
	}

	// TestByID returns ok ConnectionTestResult, auth_failed on 401, and 404 when missing.
	rec = httptest.NewRecorder()
	h.HandleTestByID(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/ext-prom/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("test by id status=%d body=%s", rec.Code, rec.Body.String())
	}
	var byIDRes monitoringquery.ConnectionTestResult
	if err := json.Unmarshal(rec.Body.Bytes(), &byIDRes); err != nil {
		t.Fatalf("decode test by id: %v", err)
	}
	if !byIDRes.OK || byIDRes.Status != monitoringquery.ConnectionTestOK || byIDRes.Version != "2.53.0" {
		t.Fatalf("test by id result = %+v", byIDRes)
	}

	mu.Lock()
	force401 = true
	mu.Unlock()
	rec = httptest.NewRecorder()
	h.HandleTestByID(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/ext-prom/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("test by id 401 status=%d body=%s", rec.Code, rec.Body.String())
	}
	byIDRes = monitoringquery.ConnectionTestResult{}
	_ = json.Unmarshal(rec.Body.Bytes(), &byIDRes)
	if byIDRes.OK || byIDRes.Status != monitoringquery.ConnectionTestAuthFailed {
		t.Fatalf("test by id 401 result = %+v, want auth_failed", byIDRes)
	}

	rec = httptest.NewRecorder()
	h.HandleTestByID(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/missing/test", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"datasource_not_found"`) {
		t.Fatalf("test by id missing status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Unconfigured handler returns 503 configured:false.
	unconfigured := NewMonitoringDatasourcesHandler(nil, nil, nil, nil)
	rec = httptest.NewRecorder()
	unconfigured.HandleList(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitoring/datasources", nil))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured status=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	unconfigured.HandleTestDraft(rec, httptest.NewRequest(http.MethodPost, "/api/v1/monitoring/datasources/test", strings.NewReader(`{}`)))
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("unconfigured test status=%d body=%s", rec.Code, rec.Body.String())
	}
}
