package monitoringquery

// This file implements AuthRoundTripper (secret-safe request auth injection) and
// a bounded ClientPool of SSRF-hardened HTTP clients keyed by datasource ID and config fingerprint.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
	"github.com/lollinoo/theia/internal/victorialogs"
)

const (
	// ProxyUserAgent is sent on every outbound query proxy request.
	ProxyUserAgent = "theia-query-proxy/1.0"

	// DefaultClientPoolSize bounds the number of cached datasource transports.
	DefaultClientPoolSize = 64
)

// AuthRoundTripper wraps an http.RoundTripper, cloning every outbound request
// before applying datasource authentication headers, Loki X-Scope-OrgID, and User-Agent.
type AuthRoundTripper struct {
	base          http.RoundTripper
	authType      domain.DatasourceAuthType
	basicUsername string
	secrets       domain.DatasourceAuthSecrets
	orgID         string
}

// NewAuthRoundTripper constructs an AuthRoundTripper wrapping base.
func NewAuthRoundTripper(
	base http.RoundTripper,
	authType domain.DatasourceAuthType,
	basicUsername string,
	secrets domain.DatasourceAuthSecrets,
	orgID string,
) *AuthRoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return &AuthRoundTripper{
		base:          base,
		authType:      authType,
		basicUsername: basicUsername,
		secrets:       secrets.Clone(),
		orgID:         strings.TrimSpace(orgID),
	}
}

// RoundTrip clones in, injects configured authentication and tenant headers without
// mutating the caller's request or logging any secret values, and delegates to base.
func (a *AuthRoundTripper) RoundTrip(in *http.Request) (*http.Response, error) {
	if in == nil {
		return nil, errors.New("outbound request is nil")
	}
	req := in.Clone(in.Context())
	if req.Header == nil {
		req.Header = make(http.Header)
	}
	req.Header.Set("User-Agent", ProxyUserAgent)

	switch a.authType {
	case domain.DatasourceAuthNone, "":
		// No authentication header required.
	case domain.DatasourceAuthBasic:
		req.SetBasicAuth(a.basicUsername, a.secrets.BasicPassword)
	case domain.DatasourceAuthBearer:
		if a.secrets.BearerToken != "" {
			req.Header.Set("Authorization", "Bearer "+a.secrets.BearerToken)
		}
	case domain.DatasourceAuthHeader:
		for rawName, val := range a.secrets.CustomHeaders {
			name := strings.TrimSpace(rawName)
			if err := domain.ValidateDatasourceHeaderName(name, domain.DatasourceAuthHeader); err != nil {
				return nil, fmt.Errorf("invalid custom header %q: %w", name, err)
			}
			if strings.ContainsAny(val, "\r\n\x00") {
				return nil, fmt.Errorf("custom header %q value contains disallowed control characters", name)
			}
			req.Header.Set(name, val)
		}
	default:
		return nil, fmt.Errorf("unsupported datasource auth_type %q", a.authType)
	}

	if a.orgID != "" && req.Header.Get("X-Scope-OrgID") == "" {
		req.Header.Set("X-Scope-OrgID", a.orgID)
	}

	return a.base.RoundTrip(req)
}

// ClientPoolConfig configures optional overrides for ClientPool (primarily for tests).
type ClientPoolConfig struct {
	MaxEntries  int
	Resolver    security.IPResolver
	DialContext func(ctx context.Context, network, addr string) (net.Conn, error)
}

type poolEntry struct {
	fingerprint string
	queryClient *http.Client
	tailClient  *http.Client
	transports  []*http.Transport
	lastUsed    time.Time
}

// ClientPool caches SSRF-safe, authenticated HTTP clients per datasource ID and
// configuration fingerprint, evicting the least-recently-used entry past MaxEntries.
type ClientPool struct {
	mu          sync.Mutex
	maxEntries  int
	resolver    security.IPResolver
	dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	entries     map[string]*poolEntry
}

// NewClientPool creates a bounded ClientPool with the provided configuration.
func NewClientPool(cfg ClientPoolConfig) *ClientPool {
	maxEntries := cfg.MaxEntries
	if maxEntries <= 0 {
		maxEntries = DefaultClientPoolSize
	}
	return &ClientPool{
		maxEntries:  maxEntries,
		resolver:    cfg.Resolver,
		dialContext: cfg.DialContext,
		entries:     make(map[string]*poolEntry),
	}
}

// GetClient returns a pooled SSRF-safe, authenticated *http.Client for ds.
// If ds's fingerprint has changed since it was cached, the old entry is replaced
// and its idle connections are closed.
func (p *ClientPool) GetClient(
	ds domain.MonitoringDatasource,
	secrets domain.DatasourceAuthSecrets,
	policy security.URLPolicy,
) *http.Client {
	fp := datasourceFingerprint(ds, policy)
	now := time.Now()

	p.mu.Lock()
	defer p.mu.Unlock()

	if entry, ok := p.entries[ds.ID]; ok && entry.fingerprint == fp {
		entry.lastUsed = now
		return entry.queryClient
	} else if ok {
		closeTransports(entry.transports)
		delete(p.entries, ds.ID)
	}

	if len(p.entries) >= p.maxEntries {
		p.evictOldestLocked()
	}

	client, tr := p.buildClient(ds, secrets, policy, false, false)
	p.entries[ds.ID] = &poolEntry{
		fingerprint: fp,
		queryClient: client,
		transports:  []*http.Transport{tr},
		lastUsed:    now,
	}
	return client
}

// GetTailClient returns a pooled SSRF-safe, authenticated *http.Client configured
// for long-lived streaming tail requests (NoClientTimeout with ResponseHeaderTimeout).
func (p *ClientPool) GetTailClient(
	ds domain.MonitoringDatasource,
	secrets domain.DatasourceAuthSecrets,
	policy security.URLPolicy,
) *http.Client {
	fp := datasourceFingerprint(ds, policy)
	now := time.Now()

	p.mu.Lock()
	defer p.mu.Unlock()

	entry, ok := p.entries[ds.ID]
	if ok && entry.fingerprint == fp {
		entry.lastUsed = now
		if entry.tailClient != nil {
			return entry.tailClient
		}
		tailClient, tailTr := p.buildClient(ds, secrets, policy, false, true)
		entry.tailClient = tailClient
		entry.transports = append(entry.transports, tailTr)
		return tailClient
	}
	if ok {
		closeTransports(entry.transports)
		delete(p.entries, ds.ID)
	}

	if len(p.entries) >= p.maxEntries {
		p.evictOldestLocked()
	}

	queryClient, queryTr := p.buildClient(ds, secrets, policy, false, false)
	tailClient, tailTr := p.buildClient(ds, secrets, policy, false, true)
	p.entries[ds.ID] = &poolEntry{
		fingerprint: fp,
		queryClient: queryClient,
		tailClient:  tailClient,
		transports:  []*http.Transport{queryTr, tailTr},
		lastUsed:    now,
	}
	return tailClient
}

// BuildEphemeralClient constructs an uncached SSRF-safe, authenticated client with
// DisableKeepAlives enabled for one-off connection tests. Callers must invoke the
// returned cleanup function when finished.
func (p *ClientPool) BuildEphemeralClient(
	ds domain.MonitoringDatasource,
	secrets domain.DatasourceAuthSecrets,
	policy security.URLPolicy,
) (*http.Client, func()) {
	client, tr := p.buildClient(ds, secrets, policy, true, false)
	return client, func() {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
}

// Invalidate evicts any cached client for datasourceID and closes its idle connections.
func (p *ClientPool) Invalidate(datasourceID string) {
	if datasourceID == "" {
		return
	}
	p.mu.Lock()
	entry, ok := p.entries[datasourceID]
	if ok {
		delete(p.entries, datasourceID)
	}
	p.mu.Unlock()

	if ok {
		closeTransports(entry.transports)
	}
}

// Close closes idle connections on all pooled transports and clears the pool.
func (p *ClientPool) Close() {
	p.mu.Lock()
	entries := p.entries
	p.entries = make(map[string]*poolEntry)
	p.mu.Unlock()

	for _, entry := range entries {
		closeTransports(entry.transports)
	}
}

func (p *ClientPool) evictOldestLocked() {
	var (
		oldestKey  string
		oldestTime time.Time
		first      = true
	)
	for id, entry := range p.entries {
		if first || entry.lastUsed.Before(oldestTime) {
			oldestKey = id
			oldestTime = entry.lastUsed
			first = false
		}
	}
	if oldestKey != "" {
		closeTransports(p.entries[oldestKey].transports)
		delete(p.entries, oldestKey)
	}
}

func (p *ClientPool) buildClient(
	ds domain.MonitoringDatasource,
	secrets domain.DatasourceAuthSecrets,
	policy security.URLPolicy,
	ephemeral bool,
	streamingTail bool,
) (*http.Client, *http.Transport) {
	timeout := datasourceTimeout(ds.TimeoutSeconds)
	opts := security.SafeHTTPClientOptions{
		Policy:            policy,
		Timeout:           timeout,
		NoClientTimeout:   streamingTail,
		TLSSkipVerify:     ds.TLSSkipVerify,
		DisableKeepAlives: ephemeral,
		Resolver:          p.resolver,
		DialContext:       p.dialContext,
	}
	if streamingTail {
		opts.ResponseHeaderTimeout = victorialogs.DefaultTailHeaderTimeout
	}

	safeClient := security.NewSafeHTTPClient(opts)
	baseTransport, _ := safeClient.Transport.(*http.Transport)

	orgID := ""
	if ds.Type == domain.DatasourceTypeLoki {
		orgID = ds.Extra.OrgID
	}
	safeClient.Transport = NewAuthRoundTripper(
		safeClient.Transport,
		ds.AuthType,
		ds.BasicUsername,
		secrets,
		orgID,
	)
	return safeClient, baseTransport
}

func closeTransports(transports []*http.Transport) {
	for _, tr := range transports {
		if tr != nil {
			tr.CloseIdleConnections()
		}
	}
}

func datasourceTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		seconds = DefaultTimeoutSeconds
	}
	if seconds > MaxTimeoutSeconds {
		seconds = MaxTimeoutSeconds
	}
	return time.Duration(seconds) * time.Second
}

func datasourceFingerprint(ds domain.MonitoringDatasource, policy security.URLPolicy) string {
	secretHash := sha256.Sum256([]byte(ds.EncryptedSecret))
	h := sha256.New()
	fmt.Fprintf(
		h,
		"url=%s|type=%s|sys=%t|auth=%s|user=%s|sec=%x|org=%s|skip=%t|to=%d|lp=%t|pr=%t",
		ds.URL,
		ds.Type,
		ds.IsSystem,
		ds.AuthType,
		ds.BasicUsername,
		secretHash,
		ds.Extra.OrgID,
		ds.TLSSkipVerify,
		ds.TimeoutSeconds,
		policy.AllowLoopback,
		policy.AllowPrivate,
	)
	return hex.EncodeToString(h.Sum(nil))
}
