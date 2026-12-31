package monitoringquery

// This file implements the unified monitoring query proxy Service that resolves
// datasources, enforces SSRF policies, manages pooled authenticated transports,
// and dispatches queries and connection tests across Prom/VM, Loki, and VictoriaLogs.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
	"github.com/lollinoo/theia/internal/victorialogs"
)

var authTokenRedactionRe = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[^\s"',;}{)(\]]+`)

// ServiceConfig configures bundled fallback URLs and optional pool/test overrides.
type ServiceConfig struct {
	BundledVictoriaMetricsURL string
	BundledVictoriaLogsURL    string
	PoolMaxEntries            int
	Resolver                  security.IPResolver
	DialContext               func(ctx context.Context, network, addr string) (net.Conn, error)
}

// Service coordinates datasource lookup, SSRF validation, credential decryption,
// transport pooling, and adapter execution for all monitoring query endpoints.
type Service struct {
	repo         domain.MonitoringDatasourceRepository
	pool         *ClientPool
	bundledVMURL string
	bundledVLURL string
}

// NewService creates a unified query proxy Service backed by repo and a bounded ClientPool.
func NewService(repo domain.MonitoringDatasourceRepository, cfg ServiceConfig) *Service {
	return &Service{
		repo: repo,
		pool: NewClientPool(ClientPoolConfig{
			MaxEntries:  cfg.PoolMaxEntries,
			Resolver:    cfg.Resolver,
			DialContext: cfg.DialContext,
		}),
		bundledVMURL: strings.TrimRight(strings.TrimSpace(cfg.BundledVictoriaMetricsURL), "/"),
		bundledVLURL: strings.TrimRight(strings.TrimSpace(cfg.BundledVictoriaLogsURL), "/"),
	}
}

// InstantQuery executes a PromQL/MetricsQL instant query against a metrics datasource.
func (s *Service) InstantQuery(ctx context.Context, req InstantQueryRequest) (*InstantQueryResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, domain.DatasourceKindMetrics)
	if err != nil {
		return nil, err
	}
	adapter := NewPromAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.Type, resolved.client, datasourceTimeout(resolved.ds.TimeoutSeconds))
	return adapter.InstantQuery(ctx, req)
}

// RangeQuery executes a PromQL/MetricsQL range query against a metrics datasource.
func (s *Service) RangeQuery(ctx context.Context, req RangeQueryRequest) (*RangeQueryResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, domain.DatasourceKindMetrics)
	if err != nil {
		return nil, err
	}
	adapter := NewPromAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.Type, resolved.client, datasourceTimeout(resolved.ds.TimeoutSeconds))
	return adapter.RangeQuery(ctx, req)
}

// Labels returns label/field names from a metrics (Prom/VM) or logs (Loki/VL) datasource.
func (s *Service) Labels(ctx context.Context, req LabelsRequest) (*LabelsResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, req.Kind)
	if err != nil {
		return nil, err
	}
	timeout := datasourceTimeout(resolved.ds.TimeoutSeconds)
	switch resolved.ds.Type {
	case domain.DatasourceTypeVictoriaMetrics, domain.DatasourceTypePrometheus:
		return NewPromAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.Type, resolved.client, timeout).Labels(ctx, req)
	case domain.DatasourceTypeLoki:
		return NewLokiAdapter(resolved.ds.ID, resolved.baseURL, resolved.client, timeout).Labels(ctx, req)
	case domain.DatasourceTypeVictoriaLogs:
		return NewVictoriaLogsAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.IsSystem, resolved.client, nil, timeout).Labels(ctx, req)
	default:
		return nil, fmt.Errorf("%w: unsupported datasource type %q", ErrBadQuery, resolved.ds.Type)
	}
}

// LabelValues returns distinct values for a label/field from a metrics or logs datasource.
func (s *Service) LabelValues(ctx context.Context, req LabelValuesRequest) (*LabelValuesResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, req.Kind)
	if err != nil {
		return nil, err
	}
	timeout := datasourceTimeout(resolved.ds.TimeoutSeconds)
	switch resolved.ds.Type {
	case domain.DatasourceTypeVictoriaMetrics, domain.DatasourceTypePrometheus:
		return NewPromAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.Type, resolved.client, timeout).LabelValues(ctx, req)
	case domain.DatasourceTypeLoki:
		return NewLokiAdapter(resolved.ds.ID, resolved.baseURL, resolved.client, timeout).LabelValues(ctx, req)
	case domain.DatasourceTypeVictoriaLogs:
		return NewVictoriaLogsAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.IsSystem, resolved.client, nil, timeout).LabelValues(ctx, req)
	default:
		return nil, fmt.Errorf("%w: unsupported datasource type %q", ErrBadQuery, resolved.ds.Type)
	}
}

// Series returns matching metric series metadata from a metrics datasource.
func (s *Service) Series(ctx context.Context, req SeriesRequest) (*SeriesResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, domain.DatasourceKindMetrics)
	if err != nil {
		return nil, err
	}
	adapter := NewPromAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.Type, resolved.client, datasourceTimeout(resolved.ds.TimeoutSeconds))
	return adapter.Series(ctx, req)
}

// QueryRawLogs executes a raw LogQL (Loki) or LogsQL (VictoriaLogs) query.
func (s *Service) QueryRawLogs(ctx context.Context, req RawLogsQueryRequest) (*RawLogsQueryResult, error) {
	resolved, err := s.resolveDatasource(ctx, req.DatasourceID, domain.DatasourceKindLogs)
	if err != nil {
		return nil, err
	}
	timeout := datasourceTimeout(resolved.ds.TimeoutSeconds)
	switch resolved.ds.Type {
	case domain.DatasourceTypeLoki:
		return NewLokiAdapter(resolved.ds.ID, resolved.baseURL, resolved.client, timeout).QueryLogs(ctx, req)
	case domain.DatasourceTypeVictoriaLogs:
		return NewVictoriaLogsAdapter(resolved.ds.ID, resolved.baseURL, resolved.ds.IsSystem, resolved.client, nil, timeout).QueryRawLogs(ctx, req)
	default:
		return nil, fmt.Errorf("%w: datasource %q is not a logs datasource", ErrBadQuery, resolved.ds.ID)
	}
}

// TestDatasourceByID tests connectivity to a persisted datasource using an ephemeral client.
func (s *Service) TestDatasourceByID(ctx context.Context, datasourceID string) (ConnectionTestResult, error) {
	if s.repo == nil {
		return ConnectionTestResult{}, ErrDatasourceNotConfigured
	}
	ds, err := s.lookupByIDOrUID(ctx, datasourceID)
	if err != nil {
		return ConnectionTestResult{}, err
	}

	rawURL := s.effectiveURL(ds)
	if rawURL == "" {
		return ConnectionTestResult{
			OK:      false,
			Status:  ConnectionTestError,
			Message: "Datasource URL is not configured",
		}, nil
	}

	policy := policyForDatasource(ds)
	parsedURL, err := security.ValidateHTTPURL(rawURL, policy)
	if err != nil {
		return testResultFromValidationErr(err), nil
	}

	var secrets domain.DatasourceAuthSecrets
	if ds.AuthType != domain.DatasourceAuthNone || strings.TrimSpace(ds.EncryptedSecret) != "" {
		secrets, err = s.repo.DecryptSecrets(ctx, ds)
		if err != nil {
			return ConnectionTestResult{}, fmt.Errorf("decrypt datasource secrets: %w", err)
		}
	}

	dsCopy := *ds
	dsCopy.URL = parsedURL.String()

	client, cleanup := s.pool.BuildEphemeralClient(dsCopy, secrets, policy)
	defer cleanup()

	return runAdapterConnectionTest(ctx, dsCopy, client), nil
}

// TestDraftDatasource tests connectivity to an unsaved datasource payload using an
// ephemeral DisableKeepAlives client while always enforcing ExternalDatasourceURLPolicy.
// When input.DatasourceID is provided and no new secrets are supplied (and !ClearSecret),
// stored secrets from that non-system datasource are reused if auth_type matches.
func (s *Service) TestDraftDatasource(ctx context.Context, input DraftDatasourceTestInput) (ConnectionTestResult, error) {
	ds := input.Datasource
	ds.IsSystem = false
	if strings.TrimSpace(ds.Name) == "" {
		ds.Name = "draft-datasource"
	}
	if err := ds.Validate(); err != nil {
		return ConnectionTestResult{
			OK:      false,
			Status:  ConnectionTestError,
			Message: err.Error(),
		}, nil
	}

	policy := security.ExternalDatasourceURLPolicy()
	parsedURL, err := security.ValidateHTTPURL(ds.URL, policy)
	if err != nil {
		return testResultFromValidationErr(err), nil
	}
	ds.URL = parsedURL.String()

	var secrets domain.DatasourceAuthSecrets
	if !input.ClearSecret && input.Secrets != nil && !input.Secrets.IsEmpty() {
		normalized, _, normErr := input.Secrets.NormalizeAndValidate(ds.AuthType)
		if normErr != nil {
			return ConnectionTestResult{
				OK:      false,
				Status:  ConnectionTestError,
				Message: normErr.Error(),
			}, nil
		}
		secrets = normalized
	} else if !input.ClearSecret && strings.TrimSpace(input.DatasourceID) != "" && ds.AuthType != domain.DatasourceAuthNone {
		if s.repo == nil {
			return ConnectionTestResult{}, ErrDatasourceNotConfigured
		}
		existing, err := s.lookupByIDOrUID(ctx, input.DatasourceID)
		if err != nil {
			return ConnectionTestResult{}, err
		}
		if existing.IsSystem {
			return ConnectionTestResult{}, domain.ErrMonitoringDatasourceSystemProtected
		}
		if existing.AuthType == ds.AuthType && strings.TrimSpace(existing.EncryptedSecret) != "" {
			if !security.SameHTTPOrigin(existing.URL, ds.URL) {
				return ConnectionTestResult{}, fmt.Errorf("%w: datasource URL origin changed; re-enter credentials to test with the new URL", ErrBadQuery)
			}
			secrets, err = s.repo.DecryptSecrets(ctx, existing)
			if err != nil {
				return ConnectionTestResult{}, fmt.Errorf("decrypt datasource secrets: %w", err)
			}
		}
	}

	client, cleanup := s.pool.BuildEphemeralClient(ds, secrets, policy)
	defer cleanup()

	return runAdapterConnectionTest(ctx, ds, client), nil
}

// ResolveStructuredVictoriaLogsClient resolves a logs datasource and constructs an
// SSRF-safe, authenticated *victorialogs.Client for M2 structured log endpoints.
func (s *Service) ResolveStructuredVictoriaLogsClient(
	ctx context.Context,
	datasourceID string,
) (*victorialogs.Client, *domain.MonitoringDatasource, error) {
	resolved, err := s.resolveDatasource(ctx, datasourceID, domain.DatasourceKindLogs)
	if err != nil {
		return nil, nil, err
	}
	if resolved.ds.Type != domain.DatasourceTypeVictoriaLogs {
		return nil, resolved.ds, fmt.Errorf("%w: datasource %q has type %q, not victorialogs", ErrBadQuery, resolved.ds.ID, resolved.ds.Type)
	}

	tailClient := s.pool.GetTailClient(*resolved.ds, resolved.secrets, resolved.policy)
	adapter := NewVictoriaLogsAdapter(
		resolved.ds.ID,
		resolved.baseURL,
		resolved.ds.IsSystem,
		resolved.client,
		tailClient,
		datasourceTimeout(resolved.ds.TimeoutSeconds),
	)
	vlClient, err := adapter.StructuredClient()
	if err != nil {
		return nil, resolved.ds, err
	}
	return vlClient, resolved.ds, nil
}

// InvalidateDatasource evicts cached HTTP transports for id.
func (s *Service) InvalidateDatasource(id string) {
	if s == nil || s.pool == nil {
		return
	}
	s.pool.Invalidate(id)
}

// Close releases idle connections across all pooled transports.
func (s *Service) Close() {
	if s == nil || s.pool == nil {
		return
	}
	s.pool.Close()
}

type resolvedDatasource struct {
	ds      *domain.MonitoringDatasource
	baseURL string
	policy  security.URLPolicy
	secrets domain.DatasourceAuthSecrets
	client  *http.Client
}

func (s *Service) resolveDatasource(
	ctx context.Context,
	datasourceID string,
	expectedKind domain.DatasourceKind,
) (*resolvedDatasource, error) {
	if s.repo == nil {
		return nil, ErrDatasourceNotConfigured
	}

	var (
		ds  *domain.MonitoringDatasource
		err error
	)
	id := strings.TrimSpace(datasourceID)
	if id != "" {
		ds, err = s.lookupByIDOrUID(ctx, id)
		if err != nil {
			return nil, err
		}
		if expectedKind != "" && ds.Kind != expectedKind {
			return nil, fmt.Errorf("%w: datasource %q is kind %q, expected %q", ErrBadQuery, ds.ID, ds.Kind, expectedKind)
		}
	} else {
		kind := expectedKind
		if kind == "" {
			kind = domain.DatasourceKindMetrics
		}
		ds, err = s.repo.GetDefaultByKind(ctx, kind)
		if err != nil {
			if errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
				return nil, ErrDatasourceNotConfigured
			}
			return nil, err
		}
	}

	rawURL := s.effectiveURL(ds)
	if rawURL == "" {
		return nil, ErrDatasourceNotConfigured
	}

	policy := policyForDatasource(ds)
	parsedURL, err := security.ValidateHTTPURL(rawURL, policy)
	if err != nil {
		return nil, err
	}

	var secrets domain.DatasourceAuthSecrets
	if ds.AuthType != domain.DatasourceAuthNone || strings.TrimSpace(ds.EncryptedSecret) != "" {
		secrets, err = s.repo.DecryptSecrets(ctx, ds)
		if err != nil {
			return nil, fmt.Errorf("decrypt datasource secrets: %w", err)
		}
	}

	dsCopy := *ds
	dsCopy.URL = parsedURL.String()
	client := s.pool.GetClient(dsCopy, secrets, policy)

	return &resolvedDatasource{
		ds:      &dsCopy,
		baseURL: dsCopy.URL,
		policy:  policy,
		secrets: secrets,
		client:  client,
	}, nil
}

func (s *Service) lookupByIDOrUID(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, domain.ErrMonitoringDatasourceNotFound
	}
	ds, err := s.repo.GetByID(ctx, id)
	if err == nil {
		return ds, nil
	}
	if !errors.Is(err, domain.ErrMonitoringDatasourceNotFound) {
		return nil, err
	}
	return s.repo.GetByUID(ctx, id)
}

func (s *Service) effectiveURL(ds *domain.MonitoringDatasource) string {
	if ds == nil {
		return ""
	}
	if u := strings.TrimRight(strings.TrimSpace(ds.URL), "/"); u != "" {
		return u
	}
	if !ds.IsSystem {
		return ""
	}
	switch ds.Kind {
	case domain.DatasourceKindMetrics:
		return s.bundledVMURL
	case domain.DatasourceKindLogs:
		return s.bundledVLURL
	default:
		return ""
	}
}

func policyForDatasource(ds *domain.MonitoringDatasource) security.URLPolicy {
	if ds != nil && ds.IsSystem {
		return security.SystemDatasourceURLPolicy()
	}
	return security.ExternalDatasourceURLPolicy()
}

func runAdapterConnectionTest(ctx context.Context, ds domain.MonitoringDatasource, client *http.Client) ConnectionTestResult {
	timeout := datasourceTimeout(ds.TimeoutSeconds)
	switch ds.Type {
	case domain.DatasourceTypeVictoriaMetrics, domain.DatasourceTypePrometheus:
		return NewPromAdapter(ds.ID, ds.URL, ds.Type, client, timeout).TestConnection(ctx)
	case domain.DatasourceTypeLoki:
		return NewLokiAdapter(ds.ID, ds.URL, client, timeout).TestConnection(ctx)
	case domain.DatasourceTypeVictoriaLogs:
		return NewVictoriaLogsAdapter(ds.ID, ds.URL, ds.IsSystem, client, nil, timeout).TestConnection(ctx)
	default:
		return ConnectionTestResult{
			OK:      false,
			Status:  ConnectionTestError,
			Message: fmt.Sprintf("Unsupported datasource type %q", ds.Type),
		}
	}
}

// Shared adapter helpers.

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = MaxResponseBytes
	}
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, ErrResponseTooLarge
	}
	return data, nil
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64*1024))
	_ = body.Close()
}

func effectiveTimeout(requestedSeconds int, fallback time.Duration) time.Duration {
	if fallback <= 0 {
		fallback = time.Duration(DefaultTimeoutSeconds) * time.Second
	}
	if fallback > time.Duration(MaxTimeoutSeconds)*time.Second {
		fallback = time.Duration(MaxTimeoutSeconds) * time.Second
	}
	if requestedSeconds <= 0 {
		return fallback
	}
	req := time.Duration(requestedSeconds) * time.Second
	if req > time.Duration(MaxTimeoutSeconds)*time.Second {
		req = time.Duration(MaxTimeoutSeconds) * time.Second
	}
	if req < fallback {
		return req
	}
	return fallback
}

func clampRawLogsLimit(limit int) int {
	if limit <= 0 {
		return DefaultRawLogsLimit
	}
	if limit > MaxRawLogsLimit {
		return MaxRawLogsLimit
	}
	return limit
}

func classifyTransportError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, security.ErrBlockedHost) {
		return fmt.Errorf("%w: blocked host address", security.ErrBlockedHost)
	}
	if errors.Is(err, security.ErrInvalidURL) {
		return fmt.Errorf("%w: %s", security.ErrInvalidURL, redactURLError(err))
	}
	if errors.Is(err, http.ErrUseLastResponse) {
		return ErrUpstreamRedirectBlocked
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if isTimeoutError(err) {
		return fmt.Errorf("%w: %s", ErrUpstreamTimeout, redactURLError(err))
	}
	return fmt.Errorf("%w: %s", ErrUpstreamFailed, redactURLError(err))
}

func testResultFromValidationErr(err error) ConnectionTestResult {
	if errors.Is(err, security.ErrBlockedHost) {
		return ConnectionTestResult{
			OK:      false,
			Status:  ConnectionTestBlocked,
			Message: "Blocked host address",
		}
	}
	return ConnectionTestResult{
		OK:      false,
		Status:  ConnectionTestError,
		Message: err.Error(),
	}
}

func testResultFromTransportErr(err error, started time.Time) ConnectionTestResult {
	latency := time.Since(started).Milliseconds()
	switch {
	case errors.Is(err, security.ErrBlockedHost):
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestBlocked,
			LatencyMS: latency,
			Message:   "Blocked host address",
		}
	case errors.Is(err, http.ErrUseLastResponse):
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: latency,
			Message:   "Upstream redirect blocked",
		}
	case isTimeoutError(err):
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestTimeout,
			LatencyMS: latency,
			Message:   "Connection timed out",
		}
	default:
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestUnreachable,
			LatencyMS: latency,
			Message:   "Upstream unreachable: " + redactURLError(err),
		}
	}
}

func checkProbeStatus(status int, readErr error, started time.Time, body []byte) (ConnectionTestResult, bool) {
	latency := time.Since(started).Milliseconds()
	if status >= 300 && status < 400 {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: latency,
			Message:   "Upstream redirect blocked",
		}, true
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestAuthFailed,
			LatencyMS: latency,
			Message:   fmt.Sprintf("Authentication failed (HTTP %d)", status),
		}, true
	}
	if readErr != nil {
		msg := "Failed to read upstream response"
		if errors.Is(readErr, ErrResponseTooLarge) {
			msg = ErrResponseTooLarge.Error()
		}
		return ConnectionTestResult{
			OK:        false,
			Status:    ConnectionTestError,
			LatencyMS: latency,
			Message:   msg,
		}, true
	}
	_ = body
	return ConnectionTestResult{}, false
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}

func redactURLError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) && urlErr.Err != nil {
		return urlErr.Err.Error()
	}
	return err.Error()
}

func validateLabelName(raw string) (string, error) {
	label := strings.TrimSpace(raw)
	if label == "" {
		return "", fmt.Errorf("%w: label is required", ErrBadQuery)
	}
	if label == "." || label == ".." {
		return "", fmt.Errorf("%w: invalid label name %q", ErrBadQuery, label)
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f {
			return "", fmt.Errorf("%w: label contains invalid control character", ErrBadQuery)
		}
	}
	return label, nil
}

func sanitizeErrorSnippet(body []byte) string {
	const (
		maxScanBytes = 4096
		maxRunes     = 256
	)
	raw := body
	if len(raw) > maxScanBytes {
		raw = raw[:maxScanBytes]
	}
	cleaned := strings.ToValidUTF8(string(raw), "\uFFFD")

	var b strings.Builder
	b.Grow(min(len(cleaned), 512))
	for _, r := range cleaned {
		switch {
		case r == '\r' || r == '\n' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f:
			// Strip ASCII control characters.
		default:
			b.WriteRune(r)
		}
	}
	trimmed := strings.TrimSpace(b.String())
	if trimmed == "" {
		return "empty response"
	}
	trimmed = authTokenRedactionRe.ReplaceAllString(trimmed, "$1 [REDACTED]")

	runes := []rune(trimmed)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "..."
	}
	return trimmed
}
