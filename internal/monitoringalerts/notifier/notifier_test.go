package notifier

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

var (
	testTrustedTLSCert tls.Certificate
	testSelfSignedCert tls.Certificate
)

// TestMain provisions an ephemeral CA and leaf certificate (exported via SSL_CERT_FILE)
// so strict-TLS drivers (Slack, Telegram) can be exercised end-to-end against in-process
// HTTPS test servers without disabling certificate verification, plus a separate untrusted
// self-signed certificate for SMTP TLSSkipVerify tests.
func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "theia-notifier-test-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}

	caCert, caKey, caPEM, err := generateTestCA()
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		fmt.Fprintf(os.Stderr, "generate test CA: %v\n", err)
		os.Exit(1)
	}

	caPath := filepath.Join(tmpDir, "ca.pem")
	if err := os.WriteFile(caPath, caPEM, 0o600); err != nil {
		_ = os.RemoveAll(tmpDir)
		fmt.Fprintf(os.Stderr, "write test CA: %v\n", err)
		os.Exit(1)
	}
	origCertFile, hadCertFile := os.LookupEnv("SSL_CERT_FILE")
	_ = os.Setenv("SSL_CERT_FILE", caPath)

	leaf, err := generateLeafCert(caCert, caKey, []string{"hooks.example.com", "hooks.slack.com", "api.telegram.org", "smtp.example.com"})
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		fmt.Fprintf(os.Stderr, "generate leaf cert: %v\n", err)
		os.Exit(1)
	}
	testTrustedTLSCert = leaf

	selfSigned, err := generateLeafCert(nil, nil, []string{"smtp.example.com"})
	if err != nil {
		_ = os.RemoveAll(tmpDir)
		fmt.Fprintf(os.Stderr, "generate self-signed cert: %v\n", err)
		os.Exit(1)
	}
	testSelfSignedCert = selfSigned

	code := m.Run()

	if hadCertFile {
		_ = os.Setenv("SSL_CERT_FILE", origCertFile)
	} else {
		_ = os.Unsetenv("SSL_CERT_FILE")
	}
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func generateTestCA() (*x509.Certificate, *ecdsa.PrivateKey, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Theia Notifier Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, nil, err
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, nil, err
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return parsed, key, pemBytes, nil
}

func generateLeafCert(caCert *x509.Certificate, caKey *ecdsa.PrivateKey, dnsNames []string) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: dnsNames[0]},
		DNSNames:     dnsNames,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	parent := tmpl
	signer := key
	if caCert != nil && caKey != nil {
		parent = caCert
		signer = caKey
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	if err != nil {
		return tls.Certificate{}, err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	return tls.X509KeyPair(certPEM, keyPEM)
}

type staticResolver struct {
	mu  sync.Mutex
	ips map[string][]netip.Addr
	err error
}

func newPublicResolver(hosts ...string) *staticResolver {
	m := make(map[string][]netip.Addr, len(hosts))
	publicIP := netip.MustParseAddr("93.184.216.34")
	for _, h := range hosts {
		m[strings.ToLower(h)] = []netip.Addr{publicIP}
	}
	return &staticResolver{ips: m}
}

func (r *staticResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	addrs, ok := r.ips[strings.ToLower(host)]
	if !ok {
		return nil, fmt.Errorf("no test DNS entry for %q", host)
	}
	out := make([]netip.Addr, len(addrs))
	copy(out, addrs)
	return out, nil
}

func redirectDialTo(targetAddr string) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	return func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, targetAddr)
	}
}

func newTestTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{testTrustedTLSCert},
	}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

func sampleEvent(eventType, severity string) NotificationEvent {
	val := 92.5
	return NotificationEvent{
		EventType:   eventType,
		Timestamp:   time.Date(2026, 12, 31, 6, 30, 0, 0, time.UTC),
		RuleID:      "rule-1",
		RuleUID:     "builtin-alert-high-cpu",
		RuleName:    "HighCPU",
		RuleGroup:   "theia_device_alerts",
		RuleKind:    string(domain.AlertRuleKindMetric),
		Fingerprint: "fp-abc123",
		Severity:    severity,
		State:       eventType,
		DeviceID:    "11111111-1111-1111-1111-111111111111",
		Hostname:    "core-rtr-01",
		Summary:     "High CPU on core-rtr-01",
		Description: "CPU utilization exceeded 85%.",
		Value:       &val,
		Labels:      map[string]string{"hostname": "core-rtr-01", "env": "prod"},
		Annotations: map[string]string{"summary": "High CPU on core-rtr-01"},
	}
}

type fakeChannelStore struct {
	mu         sync.Mutex
	channels   map[string]domain.NotificationChannel
	secrets    map[string]domain.NotificationChannelSecrets
	decryptErr error
	getErr     error
}

func newFakeChannelStore() *fakeChannelStore {
	return &fakeChannelStore{
		channels: make(map[string]domain.NotificationChannel),
		secrets:  make(map[string]domain.NotificationChannelSecrets),
	}
}

func (s *fakeChannelStore) put(ch domain.NotificationChannel, sec domain.NotificationChannelSecrets) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch.Config = ch.Config.Clone()
	s.channels[ch.ID] = ch
	s.secrets[ch.ID] = sec.Clone()
}

func (s *fakeChannelStore) GetNotificationChannelByID(_ context.Context, id string) (*domain.NotificationChannel, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.getErr != nil {
		return nil, s.getErr
	}
	ch, ok := s.channels[id]
	if !ok {
		return nil, domain.ErrNotificationChannelNotFound
	}
	cp := ch
	cp.Config = ch.Config.Clone()
	return &cp, nil
}

func (s *fakeChannelStore) DecryptNotificationChannelSecrets(_ context.Context, ch *domain.NotificationChannel) (domain.NotificationChannelSecrets, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.decryptErr != nil {
		return domain.NotificationChannelSecrets{}, s.decryptErr
	}
	if ch == nil {
		return domain.NotificationChannelSecrets{}, nil
	}
	return s.secrets[ch.ID].Clone(), nil
}

// --- Webhook tests ---

func TestWebhook_DeliverySigningHeadersAndMethods(t *testing.T) {
	tests := []struct {
		name       string
		configMeth string
		wantMethod string
	}{
		{name: "default empty uses POST", configMeth: "", wantMethod: http.MethodPost},
		{name: "explicit POST", configMeth: "POST", wantMethod: http.MethodPost},
		{name: "explicit PUT", configMeth: "put", wantMethod: http.MethodPut},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var (
				gotMethod  string
				gotHeaders http.Header
				gotBody    []byte
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotMethod = r.Method
				gotHeaders = r.Header.Clone()
				var err error
				gotBody, err = io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read body: %v", err)
				}
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(srv.Close)

			d := NewDispatcher(Config{
				Resolver:    newPublicResolver("hooks.example.com"),
				DialContext: redirectDialTo(srv.Listener.Addr().String()),
			})

			secret := "whsec_top_secret_value"
			ch := domain.NotificationChannel{
				ID:      "ch-wh",
				Name:    "NOC Webhook",
				Type:    domain.NotificationChannelTypeWebhook,
				Enabled: true,
				Config: domain.NotificationChannelConfig{
					WebhookURL:    "http://hooks.example.com/alerts",
					WebhookMethod: tc.configMeth,
					WebhookHeaders: map[string]string{
						"X-Custom-Team": "noc-ops",
					},
				},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{
				WebhookSecret:     secret,
				WebhookAuthHeader: "Bearer tok-12345",
			}, sampleEvent(EventTypeFiring, "critical"))

			if res.Status != DeliveryStatusSent || res.StatusCode != http.StatusOK || res.Attempts != 1 {
				t.Fatalf("unexpected delivery result: %+v", res)
			}
			if gotMethod != tc.wantMethod {
				t.Fatalf("method = %q, want %q", gotMethod, tc.wantMethod)
			}
			if gotHeaders.Get("Authorization") != "Bearer tok-12345" {
				t.Fatalf("Authorization = %q, want Bearer tok-12345", gotHeaders.Get("Authorization"))
			}
			if gotHeaders.Get("X-Theia-Event") != EventTypeFiring {
				t.Fatalf("X-Theia-Event = %q, want %q", gotHeaders.Get("X-Theia-Event"), EventTypeFiring)
			}
			if gotHeaders.Get("X-Custom-Team") != "noc-ops" {
				t.Fatalf("X-Custom-Team = %q, want noc-ops", gotHeaders.Get("X-Custom-Team"))
			}
			if gotHeaders.Get("Content-Type") != "application/json" {
				t.Fatalf("Content-Type = %q, want application/json", gotHeaders.Get("Content-Type"))
			}

			mac := hmac.New(sha256.New, []byte(secret))
			mac.Write(gotBody)
			wantSig := "sha256=" + hex.EncodeToString(mac.Sum(nil))
			if gotSig := gotHeaders.Get("X-Theia-Signature-256"); gotSig != wantSig {
				t.Fatalf("X-Theia-Signature-256 = %q, want %q", gotSig, wantSig)
			}

			var decoded webhookPayload
			if err := json.Unmarshal(gotBody, &decoded); err != nil {
				t.Fatalf("decode webhook payload: %v", err)
			}
			if decoded.Event != EventTypeFiring || decoded.Rule.Name != "HighCPU" || decoded.Incident.Hostname != "core-rtr-01" {
				t.Fatalf("unexpected webhook payload: %+v", decoded)
			}
		})
	}
}

func TestWebhook_RejectsReservedAndCRLFHeaders(t *testing.T) {
	d := NewDispatcher(Config{Resolver: newPublicResolver("hooks.example.com")})
	cases := []struct {
		name    string
		headers map[string]string
		auth    string
	}{
		{name: "reserved Authorization", headers: map[string]string{"Authorization": "Bearer x"}},
		{name: "reserved Host", headers: map[string]string{"Host": "evil.example"}},
		{name: "reserved Content-Type", headers: map[string]string{"content-type": "text/plain"}},
		{name: "reserved X-Theia-Signature-256", headers: map[string]string{"X-Theia-Signature-256": "fake"}},
		{name: "reserved X-Theia-Event", headers: map[string]string{"X-Theia-Event": "fake"}},
		{name: "reserved User-Agent", headers: map[string]string{"User-Agent": "fake"}},
		{name: "CRLF in custom header value", headers: map[string]string{"X-Custom": "ok\r\nX-Injected: 1"}},
		{name: "CRLF in auth header", auth: "Bearer tok\r\nX-Injected: 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := domain.NotificationChannel{
				ID:      "ch-wh",
				Name:    "WH",
				Type:    domain.NotificationChannelTypeWebhook,
				Enabled: true,
				Config: domain.NotificationChannelConfig{
					WebhookURL:     "https://hooks.example.com/hook",
					WebhookHeaders: tc.headers,
				},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{WebhookAuthHeader: tc.auth}, sampleEvent(EventTypeFiring, "warning"))
			if res.Status != DeliveryStatusFailed || res.Attempts != 1 {
				t.Fatalf("expected immediate failure without retry, got %+v", res)
			}
		})
	}
}

func TestWebhook_RedirectBlockedAndNotRetried(t *testing.T) {
	var hits atomic.Int32
	var targetHits atomic.Int32

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		targetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(target.Close)

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, target.URL+"/final", http.StatusFound)
	}))
	t.Cleanup(redirector.Close)

	d := NewDispatcher(Config{
		Resolver:    newPublicResolver("hooks.example.com"),
		DialContext: redirectDialTo(redirector.Listener.Addr().String()),
		RetryDelays: []time.Duration{time.Millisecond},
	})
	ch := domain.NotificationChannel{
		ID:      "ch-redir",
		Name:    "Redirect",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/start"},
	}

	res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
	if res.Status != DeliveryStatusFailed || res.StatusCode != http.StatusFound || res.Attempts != 1 {
		t.Fatalf("expected non-retried 302 failure, got %+v", res)
	}
	if hits.Load() != 1 || targetHits.Load() != 0 {
		t.Fatalf("redirect hits=%d target hits=%d, want 1 and 0", hits.Load(), targetHits.Load())
	}
	if !strings.Contains(strings.ToLower(res.Error), "redirect") {
		t.Fatalf("expected redirect mention in error, got %q", res.Error)
	}
}

func TestWebhook_SSRFBlocksLoopbackAndIMDS(t *testing.T) {
	blockedURLs := []string{
		"http://127.0.0.1:8080/hook",
		"http://[::1]:8080/hook",
		"http://localhost:8080/hook",
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
	}
	d := NewDispatcher(Config{
		RetryDelays: []time.Duration{time.Millisecond},
	})
	for _, rawURL := range blockedURLs {
		t.Run(rawURL, func(t *testing.T) {
			ch := domain.NotificationChannel{
				ID:      "ch-ssrf",
				Name:    "SSRF",
				Type:    domain.NotificationChannelTypeWebhook,
				Enabled: true,
				Config:  domain.NotificationChannelConfig{WebhookURL: rawURL},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "critical"))
			if res.Status != DeliveryStatusFailed || res.Attempts != 1 {
				t.Fatalf("expected immediate SSRF block without retry for %s, got %+v", rawURL, res)
			}
			if !strings.Contains(res.Error, security.ErrBlockedHost.Error()) {
				t.Fatalf("expected ErrBlockedHost in %q", res.Error)
			}
		})
	}

	t.Run("DNS resolving to IMDS is blocked without retry", func(t *testing.T) {
		var dialCalled atomic.Bool
		d2 := NewDispatcher(Config{
			Resolver: &staticResolver{ips: map[string][]netip.Addr{
				"rebind.example.com": {netip.MustParseAddr("169.254.169.254")},
			}},
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				dialCalled.Store(true)
				return nil, errors.New("should never dial")
			},
			RetryDelays: []time.Duration{time.Millisecond},
		})
		ch := domain.NotificationChannel{
			ID:      "ch-rebind",
			Name:    "Rebind",
			Type:    domain.NotificationChannelTypeWebhook,
			Enabled: true,
			Config:  domain.NotificationChannelConfig{WebhookURL: "https://rebind.example.com/hook"},
		}
		res := d2.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "critical"))
		if dialCalled.Load() {
			t.Fatal("DialContext must not be called when DNS resolves to IMDS")
		}
		if res.Status != DeliveryStatusFailed || res.Attempts != 1 || !strings.Contains(res.Error, security.ErrBlockedHost.Error()) {
			t.Fatalf("unexpected DNS SSRF result: %+v", res)
		}
	})
}

func TestWebhook_RedactsQueryStringInErrors(t *testing.T) {
	secretQuery := "super-secret-query-token-987654"
	rawURL := "https://hooks.example.com/ingest?token=" + secretQuery + "&api_key=another-secret"

	d := NewDispatcher(Config{
		Resolver: newPublicResolver("hooks.example.com"),
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// Return a plain dial error so http.Client.Do produces a real single *url.Error carrying rawURL.
			return nil, errors.New("connection refused")
		},
		MaxAttempts: 1,
	})

	ch := domain.NotificationChannel{
		ID:      "ch-redact",
		Name:    "Redact",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: rawURL},
	}

	res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
	if res.Status != DeliveryStatusFailed {
		t.Fatalf("expected failure, got %+v", res)
	}
	if strings.Contains(res.Error, secretQuery) || strings.Contains(res.Error, "another-secret") || strings.Contains(res.Error, "?token=") {
		t.Fatalf("query string leaked in webhook error: %q", res.Error)
	}
	if !strings.Contains(res.Error, "https://hooks.example.com/ingest") {
		t.Fatalf("expected redacted base URL in error, got %q", res.Error)
	}
}

// --- Telegram tests ---

func TestTelegram_PlainTextTruncationAndThreadID(t *testing.T) {
	const botToken = "123456789:ABCDEFghijklmnopQRSTuvwxyz0123456789"
	var (
		gotPath string
		gotBody telegramSendMessagePayload
	)

	srv := newTestTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode telegram body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))

	d := NewDispatcher(Config{
		Resolver:    newPublicResolver("api.telegram.org"),
		DialContext: redirectDialTo(srv.Listener.Addr().String()),
	})

	threadID := int64(42)
	ch := domain.NotificationChannel{
		ID:      "ch-tg",
		Name:    "Telegram Ops",
		Type:    domain.NotificationChannelTypeTelegram,
		Enabled: true,
		Config: domain.NotificationChannelConfig{
			TelegramChatID:     "-1001234567890",
			TelegramThreadID:   &threadID,
			TelegramAPIBaseURL: "https://api.telegram.org",
		},
	}

	ev := sampleEvent(EventTypeFiring, "critical")
	ev.Description = strings.Repeat("é", 4500) // multi-byte runes to confirm rune (not byte) truncation
	res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{TelegramBotToken: botToken}, ev)

	if res.Status != DeliveryStatusSent || res.StatusCode != http.StatusOK {
		t.Fatalf("unexpected telegram result: %+v", res)
	}
	if gotPath != "/bot"+botToken+"/sendMessage" {
		t.Fatalf("unexpected path: %q", gotPath)
	}
	if gotBody.ChatID != "-1001234567890" {
		t.Fatalf("chat_id = %q, want -1001234567890", gotBody.ChatID)
	}
	if gotBody.MessageThreadID == nil || *gotBody.MessageThreadID != 42 {
		t.Fatalf("message_thread_id = %v, want 42", gotBody.MessageThreadID)
	}
	if !gotBody.DisableWebPagePreview {
		t.Fatal("expected disable_web_page_preview=true")
	}
	if !strings.HasPrefix(gotBody.Text, "[FIRING] [CRITICAL] HighCPU") {
		t.Fatalf("unexpected telegram text prefix: %q", gotBody.Text[:min(40, len(gotBody.Text))])
	}
	if count := utf8.RuneCountInString(gotBody.Text); count != telegramMaxTextRunes {
		t.Fatalf("rune count = %d, want %d", count, telegramMaxTextRunes)
	}
	if !strings.HasSuffix(gotBody.Text, "...") {
		t.Fatal("expected truncated telegram text to end with ellipsis")
	}
}

func TestTelegram_TokenNeverLeaksInErrors(t *testing.T) {
	const botToken = "987654321:SUPERSECRET_TELEGRAM_TOKEN_abcdef123456"

	t.Run("url.Error network failure scrubs token", func(t *testing.T) {
		d := NewDispatcher(Config{
			Resolver: newPublicResolver("api.telegram.org"),
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return nil, &url.Error{
					Op:  "Post",
					URL: "https://api.telegram.org/bot" + botToken + "/sendMessage",
					Err: errors.New("dial failed for /bot" + botToken + "/sendMessage"),
				}
			},
			MaxAttempts: 1,
		})
		ch := domain.NotificationChannel{
			ID:      "ch-tg-err",
			Name:    "TG Err",
			Type:    domain.NotificationChannelTypeTelegram,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				TelegramChatID:     "-100123",
				TelegramAPIBaseURL: "https://api.telegram.org",
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{TelegramBotToken: botToken}, sampleEvent(EventTypeFiring, "critical"))
		if res.Status != DeliveryStatusFailed {
			t.Fatalf("expected failure, got %+v", res)
		}
		if strings.Contains(res.Error, botToken) {
			t.Fatalf("telegram bot token leaked in transport error: %q", res.Error)
		}
	})

	for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
		t.Run(fmt.Sprintf("HTTP %d never leaks token", statusCode), func(t *testing.T) {
			srv := newTestTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(statusCode)
				_, _ = w.Write([]byte("error mentioning " + botToken))
			}))
			d := NewDispatcher(Config{
				Resolver:    newPublicResolver("api.telegram.org"),
				DialContext: redirectDialTo(srv.Listener.Addr().String()),
				MaxAttempts: 1,
			})
			ch := domain.NotificationChannel{
				ID:      "ch-tg-http",
				Name:    "TG HTTP",
				Type:    domain.NotificationChannelTypeTelegram,
				Enabled: true,
				Config: domain.NotificationChannelConfig{
					TelegramChatID:     "-100123",
					TelegramAPIBaseURL: "https://api.telegram.org",
				},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{TelegramBotToken: botToken}, sampleEvent(EventTypeFiring, "critical"))
			if res.Status != DeliveryStatusFailed || res.StatusCode != statusCode {
				t.Fatalf("expected HTTP %d failure, got %+v", statusCode, res)
			}
			if strings.Contains(res.Error, botToken) {
				t.Fatalf("telegram bot token leaked in HTTP %d error: %q", statusCode, res.Error)
			}
		})
	}
}

// --- Slack tests ---

func TestSlack_EncryptedWebhookDeliveryAndSeverityColors(t *testing.T) {
	const slackURL = "https://hooks.slack.com/services/T00000000/B00000000/SECRETTOKEN123456789"

	cases := []struct {
		name      string
		eventType string
		severity  string
		wantColor string
	}{
		{name: "critical firing", eventType: EventTypeFiring, severity: "critical", wantColor: "#e11d48"},
		{name: "warning firing", eventType: EventTypeFiring, severity: "warning", wantColor: "#d97706"},
		{name: "info firing", eventType: EventTypeFiring, severity: "info", wantColor: "#2563eb"},
		{name: "resolved overrides severity", eventType: EventTypeResolved, severity: "critical", wantColor: "#16a34a"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var (
				gotPath string
				gotBody slackWebhookPayload
			)
			srv := newTestTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
					t.Errorf("decode slack payload: %v", err)
				}
				w.WriteHeader(http.StatusOK)
			}))

			store := newFakeChannelStore()
			ch := domain.NotificationChannel{
				ID:              "ch-slack",
				Name:            "Slack NOC",
				Type:            domain.NotificationChannelTypeSlack,
				Enabled:         true,
				EncryptedSecret: "theia:v1:ciphertext-placeholder",
				Config: domain.NotificationChannelConfig{
					SlackChannel:  "#noc-alerts",
					SlackUsername: "Theia Bot",
				},
			}
			store.put(ch, domain.NotificationChannelSecrets{SlackWebhookURL: slackURL})

			results := make(chan DeliveryResult, 1)
			d := NewDispatcher(Config{
				Store:       store,
				Workers:     1,
				Resolver:    newPublicResolver("hooks.slack.com"),
				DialContext: redirectDialTo(srv.Listener.Addr().String()),
				OnDeliveryResult: func(_ context.Context, result DeliveryResult) {
					results <- result
				},
			})
			d.Start()
			if ok := d.Enqueue(DeliveryJob{ChannelID: "ch-slack", Event: sampleEvent(tc.eventType, tc.severity)}); !ok {
				t.Fatal("expected enqueue to succeed")
			}
			d.Stop()

			res := <-results
			if res.Status != DeliveryStatusSent || res.StatusCode != http.StatusOK {
				t.Fatalf("unexpected slack delivery result: %+v", res)
			}
			if gotPath != "/services/T00000000/B00000000/SECRETTOKEN123456789" {
				t.Fatalf("unexpected slack webhook path: %q", gotPath)
			}
			if gotBody.Channel != "#noc-alerts" || gotBody.Username != "Theia Bot" {
				t.Fatalf("unexpected slack channel/username: %+v", gotBody)
			}
			if len(gotBody.Attachments) != 1 || gotBody.Attachments[0].Color != tc.wantColor {
				t.Fatalf("slack attachment color = %+v, want %s", gotBody.Attachments, tc.wantColor)
			}
		})
	}
}

func TestSlack_WebhookURLNeverLeaksInErrorsAndRequiresHTTPS(t *testing.T) {
	const slackURL = "https://hooks.slack.com/services/T11111111/B22222222/ULTRASECRETURLTOKEN"

	t.Run("url.Error network failure scrubs slack_webhook_url", func(t *testing.T) {
		d := NewDispatcher(Config{
			Resolver: newPublicResolver("hooks.slack.com"),
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return nil, &url.Error{
					Op:  "Post",
					URL: slackURL,
					Err: errors.New("connection reset calling " + slackURL),
				}
			},
			MaxAttempts: 1,
		})
		ch := domain.NotificationChannel{
			ID:      "ch-slack-err",
			Name:    "Slack Err",
			Type:    domain.NotificationChannelTypeSlack,
			Enabled: true,
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{SlackWebhookURL: slackURL}, sampleEvent(EventTypeFiring, "critical"))
		if res.Status != DeliveryStatusFailed {
			t.Fatalf("expected failure, got %+v", res)
		}
		if strings.Contains(res.Error, slackURL) || strings.Contains(res.Error, "ULTRASECRETURLTOKEN") {
			t.Fatalf("slack_webhook_url leaked in transport error: %q", res.Error)
		}
	})

	t.Run("non-2xx response never leaks slack_webhook_url", func(t *testing.T) {
		srv := newTestTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("denied for " + slackURL))
		}))
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("hooks.slack.com"),
			DialContext: redirectDialTo(srv.Listener.Addr().String()),
			MaxAttempts: 1,
		})
		ch := domain.NotificationChannel{
			ID:      "ch-slack-403",
			Name:    "Slack 403",
			Type:    domain.NotificationChannelTypeSlack,
			Enabled: true,
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{SlackWebhookURL: slackURL}, sampleEvent(EventTypeFiring, "critical"))
		if res.Status != DeliveryStatusFailed || res.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 failure, got %+v", res)
		}
		if strings.Contains(res.Error, slackURL) || strings.Contains(res.Error, "ULTRASECRETURLTOKEN") {
			t.Fatalf("slack_webhook_url leaked in HTTP 403 error: %q", res.Error)
		}
	})

	t.Run("http scheme rejected without leaking URL", func(t *testing.T) {
		plainURL := "http://hooks.slack.com/services/T111/B222/SECRET"
		d := NewDispatcher(Config{Resolver: newPublicResolver("hooks.slack.com"), MaxAttempts: 1})
		ch := domain.NotificationChannel{ID: "ch-slack-http", Name: "Slack HTTP", Type: domain.NotificationChannelTypeSlack, Enabled: true}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{SlackWebhookURL: plainURL}, sampleEvent(EventTypeFiring, "info"))
		if res.Status != DeliveryStatusFailed || !strings.Contains(strings.ToLower(res.Error), "https") {
			t.Fatalf("expected https rejection, got %+v", res)
		}
		if strings.Contains(res.Error, "SECRET") {
			t.Fatalf("secret leaked in scheme error: %q", res.Error)
		}
	})
}

// --- Email (SMTP) tests ---

type mockSMTPServer struct {
	addr string
	ln   net.Listener
	wg   sync.WaitGroup

	mu         sync.Mutex
	usedTLS    bool
	authPlain  string
	mailFrom   string
	rcptTo     []string
	rawMessage string
}

type mockSMTPOptions struct {
	implicitTLS   bool
	offerStartTLS bool
	tlsCert       tls.Certificate
	rcptCode      int
	rcptMsg       string
	authFail      bool
}

func startMockSMTPServer(t *testing.T, opts mockSMTPOptions) *mockSMTPServer {
	t.Helper()
	var (
		ln  net.Listener
		err error
	)
	if opts.implicitTLS {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
			MinVersion:   tls.VersionTLS12,
			Certificates: []tls.Certificate{opts.tlsCert},
		})
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen mock SMTP: %v", err)
	}

	s := &mockSMTPServer{addr: ln.Addr().String(), ln: ln}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			s.wg.Add(1)
			go func(c net.Conn) {
				defer s.wg.Done()
				s.handleConn(c, opts)
			}(conn)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *mockSMTPServer) handleConn(conn net.Conn, opts mockSMTPOptions) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	isTLS := opts.implicitTLS
	if isTLS {
		s.mu.Lock()
		s.usedTLS = true
		s.mu.Unlock()
	}

	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	writeLine := func(line string) bool {
		if _, err := rw.WriteString(line + "\r\n"); err != nil {
			return false
		}
		return rw.Flush() == nil
	}

	if !writeLine("220 smtp.example.com ESMTP ready") {
		return
	}

	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)

		switch {
		case strings.HasPrefix(upper, "EHLO ") || strings.HasPrefix(upper, "HELO "):
			writeLine("250-smtp.example.com")
			if !isTLS && opts.offerStartTLS {
				writeLine("250-STARTTLS")
			}
			if isTLS {
				writeLine("250-AUTH PLAIN")
			}
			writeLine("250 OK")

		case upper == "STARTTLS":
			if !opts.offerStartTLS || isTLS {
				writeLine("502 Command not implemented")
				continue
			}
			if !writeLine("220 Ready to start TLS") {
				return
			}
			tlsConn := tls.Server(conn, &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{opts.tlsCert},
			})
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			conn = tlsConn
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
			isTLS = true
			s.mu.Lock()
			s.usedTLS = true
			s.mu.Unlock()

		case strings.HasPrefix(upper, "AUTH PLAIN"):
			payload := strings.TrimSpace(line[len("AUTH PLAIN"):])
			if payload == "" {
				writeLine("334 ")
				payload, err = rw.ReadString('\n')
				if err != nil {
					return
				}
				payload = strings.TrimSpace(payload)
			}
			if opts.authFail {
				writeLine("535 5.7.8 Authentication failed")
				continue
			}
			decoded, _ := base64.StdEncoding.DecodeString(payload)
			s.mu.Lock()
			s.authPlain = string(decoded)
			s.mu.Unlock()
			writeLine("235 2.7.0 Authentication successful")

		case strings.HasPrefix(upper, "MAIL FROM:"):
			s.mu.Lock()
			s.mailFrom = strings.TrimSpace(line[len("MAIL FROM:"):])
			s.mu.Unlock()
			writeLine("250 OK")

		case strings.HasPrefix(upper, "RCPT TO:"):
			if opts.rcptCode != 0 {
				writeLine(fmt.Sprintf("%d %s", opts.rcptCode, opts.rcptMsg))
				continue
			}
			s.mu.Lock()
			s.rcptTo = append(s.rcptTo, strings.TrimSpace(line[len("RCPT TO:"):]))
			s.mu.Unlock()
			writeLine("250 OK")

		case upper == "DATA":
			if !writeLine("354 End data with <CR><LF>.<CR><LF>") {
				return
			}
			var msg strings.Builder
			for {
				dataLine, err := rw.ReadString('\n')
				if err != nil {
					return
				}
				if dataLine == ".\r\n" || dataLine == ".\n" {
					break
				}
				msg.WriteString(strings.TrimPrefix(dataLine, "."))
			}
			s.mu.Lock()
			s.rawMessage = msg.String()
			s.mu.Unlock()
			writeLine("250 OK queued")

		case upper == "QUIT":
			writeLine("221 Bye")
			return

		default:
			writeLine("500 Unrecognized command")
		}
	}
}

func TestEmail_ModesStartTLSDowngradeRefusalAndPrefix(t *testing.T) {
	t.Run("none passwordless mode succeeds", func(t *testing.T) {
		srv := startMockSMTPServer(t, mockSMTPOptions{offerStartTLS: false})
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("smtp.example.com"),
			DialContext: redirectDialTo(srv.addr),
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-none",
			Name:    "Plain Relay",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:          "smtp.example.com",
				SMTPPort:          25,
				SMTPFrom:          "alerts@example.com",
				SMTPTo:            []string{"noc@example.com"},
				SMTPTLSMode:       domain.SMTPTLSModeNone,
				SMTPSubjectPrefix: "[PROD-NOC]",
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
		if res.Status != DeliveryStatusSent || res.StatusCode != 250 {
			t.Fatalf("unexpected smtp none result: %+v", res)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if srv.usedTLS {
			t.Fatal("expected plaintext connection in none mode")
		}
		if !strings.Contains(srv.rawMessage, "Subject: [PROD-NOC] [FIRING] [WARNING] HighCPU - core-rtr-01\r\n") {
			t.Fatalf("unexpected subject in message:\n%s", srv.rawMessage)
		}
	})

	t.Run("starttls with self-signed cert and TLSSkipVerify succeeds", func(t *testing.T) {
		srv := startMockSMTPServer(t, mockSMTPOptions{
			offerStartTLS: true,
			tlsCert:       testSelfSignedCert,
		})
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("smtp.example.com"),
			DialContext: redirectDialTo(srv.addr),
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-starttls",
			Name:    "STARTTLS Relay",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:          "smtp.example.com",
				SMTPPort:          587,
				SMTPUsername:      "mailer",
				SMTPFrom:          "alerts@example.com",
				SMTPTo:            []string{"noc@example.com"},
				SMTPTLSMode:       domain.SMTPTLSModeStartTLS,
				SMTPSubjectPrefix: "[THEIA]",
				TLSSkipVerify:     true,
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{SMTPPassword: "smtp-secret-password"}, sampleEvent(EventTypeFiring, "critical"))
		if res.Status != DeliveryStatusSent || res.StatusCode != 250 {
			t.Fatalf("unexpected starttls result: %+v", res)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !srv.usedTLS {
			t.Fatal("expected STARTTLS upgrade")
		}
		if srv.authPlain != "\x00mailer\x00smtp-secret-password" {
			t.Fatalf("unexpected AUTH PLAIN payload: %q", srv.authPlain)
		}
		if !strings.Contains(srv.rawMessage, "Subject: [THEIA] [FIRING] [CRITICAL] HighCPU - core-rtr-01\r\n") {
			t.Fatalf("missing subject prefix in message:\n%s", srv.rawMessage)
		}
	})

	t.Run("missing STARTTLS fails instead of downgrading", func(t *testing.T) {
		srv := startMockSMTPServer(t, mockSMTPOptions{offerStartTLS: false})
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("smtp.example.com"),
			DialContext: redirectDialTo(srv.addr),
			RetryDelays: []time.Duration{time.Millisecond},
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-no-stls",
			Name:    "No STARTTLS",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:    "smtp.example.com",
				SMTPPort:    587,
				SMTPFrom:    "alerts@example.com",
				SMTPTo:      []string{"noc@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeStartTLS,
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "critical"))
		if res.Status != DeliveryStatusFailed || res.Attempts != 1 {
			t.Fatalf("expected non-retried failure on missing STARTTLS, got %+v", res)
		}
		if !strings.Contains(res.Error, "STARTTLS") {
			t.Fatalf("expected STARTTLS error message, got %q", res.Error)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if srv.rawMessage != "" {
			t.Fatal("server received message despite missing STARTTLS")
		}
	})

	t.Run("implicit tls mode succeeds", func(t *testing.T) {
		srv := startMockSMTPServer(t, mockSMTPOptions{
			implicitTLS: true,
			tlsCert:     testSelfSignedCert,
		})
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("smtp.example.com"),
			DialContext: redirectDialTo(srv.addr),
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-tls",
			Name:    "Implicit TLS Relay",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:      "smtp.example.com",
				SMTPPort:      465,
				SMTPFrom:      "alerts@example.com",
				SMTPTo:        []string{"noc@example.com"},
				SMTPTLSMode:   domain.SMTPTLSModeTLS,
				TLSSkipVerify: true,
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeResolved, "info"))
		if res.Status != DeliveryStatusSent || res.StatusCode != 250 {
			t.Fatalf("unexpected implicit TLS result: %+v", res)
		}
		srv.mu.Lock()
		defer srv.mu.Unlock()
		if !srv.usedTLS {
			t.Fatal("expected implicit TLS connection")
		}
	})

	t.Run("SSRF loopback blocked by NewSafeDialContext", func(t *testing.T) {
		d := NewDispatcher(Config{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("base DialContext must not be called for loopback SMTP host")
				return nil, nil
			},
			MaxAttempts: 2,
			RetryDelays: []time.Duration{time.Millisecond},
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-loop",
			Name:    "Loopback SMTP",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:    "127.0.0.1",
				SMTPPort:    25,
				SMTPFrom:    "alerts@example.com",
				SMTPTo:      []string{"noc@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeNone,
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
		if res.Status != DeliveryStatusFailed || res.Attempts != 1 || !strings.Contains(res.Error, security.ErrBlockedHost.Error()) {
			t.Fatalf("expected SSRF block without retry, got %+v", res)
		}
	})
}

func TestEmail_RejectsCRLFInjectionAndAuthWithNoneTLS(t *testing.T) {
	d := NewDispatcher(Config{
		Resolver: newPublicResolver("smtp.example.com"),
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			t.Fatal("DialContext must not be called when email config validation fails")
			return nil, nil
		},
		MaxAttempts: 1,
	})

	baseCfg := domain.NotificationChannelConfig{
		SMTPHost:    "smtp.example.com",
		SMTPPort:    587,
		SMTPFrom:    "alerts@example.com",
		SMTPTo:      []string{"noc@example.com"},
		SMTPTLSMode: domain.SMTPTLSModeStartTLS,
	}

	cases := []struct {
		name    string
		mutate  func(*domain.NotificationChannelConfig, *domain.NotificationChannelSecrets)
		wantErr string
	}{
		{
			name:    "CRLF in smtp_host",
			mutate:  func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) { c.SMTPHost = "smtp.example.com\r\nevil" },
			wantErr: "smtp_host",
		},
		{
			name:    "CRLF in smtp_username",
			mutate:  func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) { c.SMTPUsername = "user\r\nname" },
			wantErr: "control characters",
		},
		{
			name:    "CRLF in smtp_password",
			mutate:  func(_ *domain.NotificationChannelConfig, s *domain.NotificationChannelSecrets) { s.SMTPPassword = "pw\r\n" },
			wantErr: "control characters",
		},
		{
			name:    "CRLF in smtp_from",
			mutate:  func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) { c.SMTPFrom = "a@example.com\r\nBcc: x@example.com" },
			wantErr: "smtp_from",
		},
		{
			name:    "CRLF in smtp_to",
			mutate:  func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) { c.SMTPTo = []string{"noc@example.com\nBcc: x@example.com"} },
			wantErr: "smtp_to",
		},
		{
			name:    "CRLF in smtp_subject_prefix",
			mutate:  func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) { c.SMTPSubjectPrefix = "[OPS]\r\nBcc: x@example.com" },
			wantErr: "smtp_subject_prefix",
		},
		{
			name: "username rejected when smtp_tls_mode is none",
			mutate: func(c *domain.NotificationChannelConfig, _ *domain.NotificationChannelSecrets) {
				c.SMTPTLSMode = domain.SMTPTLSModeNone
				c.SMTPUsername = "relay-user"
			},
			wantErr: "requires TLS or STARTTLS",
		},
		{
			name: "password rejected when smtp_tls_mode is none",
			mutate: func(c *domain.NotificationChannelConfig, s *domain.NotificationChannelSecrets) {
				c.SMTPTLSMode = domain.SMTPTLSModeNone
				s.SMTPPassword = "secret-password"
			},
			wantErr: "requires TLS or STARTTLS",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseCfg.Clone()
			sec := domain.NotificationChannelSecrets{}
			tc.mutate(&cfg, &sec)
			ch := domain.NotificationChannel{
				ID:      "ch-smtp-bad",
				Name:    "Bad SMTP",
				Type:    domain.NotificationChannelTypeEmail,
				Enabled: true,
				Config:  cfg,
			}
			res := d.SendSync(context.Background(), ch, sec, sampleEvent(EventTypeFiring, "warning"))
			if res.Status != DeliveryStatusFailed || !strings.Contains(res.Error, tc.wantErr) {
				t.Fatalf("got result %+v, want error containing %q", res, tc.wantErr)
			}
		})
	}
}

// --- Dispatcher retry, queue, origin binding, test & lifecycle tests ---

func TestDispatcher_RetryPolicyHTTPAndSMTP(t *testing.T) {
	retryableHTTP := []int{408, 429, 500, 503}
	for _, code := range retryableHTTP {
		t.Run(fmt.Sprintf("HTTP_%d_retried_3_times", code), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				w.WriteHeader(code)
			}))
			t.Cleanup(srv.Close)

			d := NewDispatcher(Config{
				Resolver:    newPublicResolver("hooks.example.com"),
				DialContext: redirectDialTo(srv.Listener.Addr().String()),
				MaxAttempts: 3,
				RetryDelays: []time.Duration{time.Millisecond, time.Millisecond},
			})
			ch := domain.NotificationChannel{
				ID:      "ch-retry",
				Name:    "Retry",
				Type:    domain.NotificationChannelTypeWebhook,
				Enabled: true,
				Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/retry"},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
			if res.Status != DeliveryStatusFailed || res.Attempts != 3 || int(hits.Load()) != 3 || res.StatusCode != code {
				t.Fatalf("expected 3 retry attempts for HTTP %d, got res=%+v hits=%d", code, res, hits.Load())
			}
		})
	}

	t.Run("HTTP_503_succeeds_on_3rd_attempt", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if hits.Add(1) < 3 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("hooks.example.com"),
			DialContext: redirectDialTo(srv.Listener.Addr().String()),
			MaxAttempts: 3,
			RetryDelays: []time.Duration{time.Millisecond, time.Millisecond},
		})
		ch := domain.NotificationChannel{
			ID:      "ch-recover",
			Name:    "Recover",
			Type:    domain.NotificationChannelTypeWebhook,
			Enabled: true,
			Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/recover"},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
		if res.Status != DeliveryStatusSent || res.Attempts != 3 || res.StatusCode != http.StatusOK {
			t.Fatalf("expected success on 3rd attempt, got %+v", res)
		}
	})

	nonRetryableHTTP := []int{400, 401, 403, 404, 302}
	for _, code := range nonRetryableHTTP {
		t.Run(fmt.Sprintf("HTTP_%d_not_retried", code), func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				hits.Add(1)
				if code == 302 {
					w.Header().Set("Location", "http://hooks.example.com/other")
				}
				w.WriteHeader(code)
			}))
			t.Cleanup(srv.Close)

			d := NewDispatcher(Config{
				Resolver:    newPublicResolver("hooks.example.com"),
				DialContext: redirectDialTo(srv.Listener.Addr().String()),
				MaxAttempts: 3,
				RetryDelays: []time.Duration{time.Millisecond, time.Millisecond},
			})
			ch := domain.NotificationChannel{
				ID:      "ch-noretry",
				Name:    "NoRetry",
				Type:    domain.NotificationChannelTypeWebhook,
				Enabled: true,
				Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/noretry"},
			}
			res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
			if res.Status != DeliveryStatusFailed || res.Attempts != 1 || int(hits.Load()) != 1 || res.StatusCode != code {
				t.Fatalf("expected 1 attempt for HTTP %d, got res=%+v hits=%d", code, res, hits.Load())
			}
		})
	}

	t.Run("SMTP_550_not_retried", func(t *testing.T) {
		srv := startMockSMTPServer(t, mockSMTPOptions{rcptCode: 550, rcptMsg: "5.1.1 User unknown"})
		d := NewDispatcher(Config{
			Resolver:    newPublicResolver("smtp.example.com"),
			DialContext: redirectDialTo(srv.addr),
			MaxAttempts: 3,
			RetryDelays: []time.Duration{time.Millisecond, time.Millisecond},
		})
		ch := domain.NotificationChannel{
			ID:      "ch-smtp-550",
			Name:    "SMTP 550",
			Type:    domain.NotificationChannelTypeEmail,
			Enabled: true,
			Config: domain.NotificationChannelConfig{
				SMTPHost:    "smtp.example.com",
				SMTPPort:    25,
				SMTPFrom:    "alerts@example.com",
				SMTPTo:      []string{"missing@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeNone,
			},
		}
		res := d.SendSync(context.Background(), ch, domain.NotificationChannelSecrets{}, sampleEvent(EventTypeFiring, "warning"))
		if res.Status != DeliveryStatusFailed || res.StatusCode != 550 || res.Attempts != 1 {
			t.Fatalf("expected single-attempt SMTP 550 failure, got %+v", res)
		}
	})
}

func TestDispatcher_QueueOverflowReportsDropped(t *testing.T) {
	var (
		mu      sync.Mutex
		dropped []DeliveryResult
	)
	d := NewDispatcher(Config{
		QueueCapacity: 1,
		Workers:       1,
		OnDeliveryResult: func(_ context.Context, result DeliveryResult) {
			mu.Lock()
			dropped = append(dropped, result)
			mu.Unlock()
		},
	})
	// Do not call Start() so the single-slot queue fills deterministically.
	if ok := d.Enqueue(DeliveryJob{ChannelID: "ch-1", Event: sampleEvent(EventTypeFiring, "critical")}); !ok {
		t.Fatal("first enqueue should succeed")
	}
	if ok := d.Enqueue(DeliveryJob{ChannelID: "ch-2", Event: sampleEvent(EventTypeFiring, "warning")}); ok {
		t.Fatal("second enqueue should fail when queue is full")
	}
	d.Stop()

	mu.Lock()
	defer mu.Unlock()
	if len(dropped) != 1 {
		t.Fatalf("expected 1 dropped callback, got %d (%+v)", len(dropped), dropped)
	}
	if dropped[0].Status != DeliveryStatusDropped || dropped[0].ChannelID != "ch-2" {
		t.Fatalf("unexpected dropped result: %+v", dropped[0])
	}
}

func TestCheckChannelSecretOriginBinding(t *testing.T) {
	tests := []struct {
		name        string
		existing    domain.NotificationChannel
		updatedType domain.NotificationChannelType
		updatedCfg  domain.NotificationChannelConfig
		wantErr     error
	}{
		{
			name: "webhook same origin path change allowed",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeWebhook,
				Config: domain.NotificationChannelConfig{WebhookURL: "https://Hooks.Example.com:443/v1/old"},
			},
			updatedType: domain.NotificationChannelTypeWebhook,
			updatedCfg:  domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/v2/new"},
		},
		{
			name: "webhook host change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeWebhook,
				Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/hook"},
			},
			updatedType: domain.NotificationChannelTypeWebhook,
			updatedCfg:  domain.NotificationChannelConfig{WebhookURL: "https://evil.example.com/hook"},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "webhook scheme change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeWebhook,
				Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/hook"},
			},
			updatedType: domain.NotificationChannelTypeWebhook,
			updatedCfg:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/hook"},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "webhook port change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeWebhook,
				Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com:8443/hook"},
			},
			updatedType: domain.NotificationChannelTypeWebhook,
			updatedCfg:  domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com:9443/hook"},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "telegram default vs explicit matching origin allowed",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeTelegram,
				Config: domain.NotificationChannelConfig{TelegramAPIBaseURL: ""},
			},
			updatedType: domain.NotificationChannelTypeTelegram,
			updatedCfg:  domain.NotificationChannelConfig{TelegramAPIBaseURL: "https://api.telegram.org:443"},
		},
		{
			name: "telegram API base origin change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeTelegram,
				Config: domain.NotificationChannelConfig{TelegramAPIBaseURL: "https://api.telegram.org"},
			},
			updatedType: domain.NotificationChannelTypeTelegram,
			updatedCfg:  domain.NotificationChannelConfig{TelegramAPIBaseURL: "https://proxy.attacker.example"},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "email host change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeEmail,
				Config: domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeStartTLS},
			},
			updatedType: domain.NotificationChannelTypeEmail,
			updatedCfg:  domain.NotificationChannelConfig{SMTPHost: "smtp2.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeStartTLS},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "email port change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeEmail,
				Config: domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeStartTLS},
			},
			updatedType: domain.NotificationChannelTypeEmail,
			updatedCfg:  domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPTLSMode: domain.SMTPTLSModeTLS},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "email starttls to none downgrade rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeEmail,
				Config: domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeStartTLS},
			},
			updatedType: domain.NotificationChannelTypeEmail,
			updatedCfg:  domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeNone},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "email tls to none downgrade rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeEmail,
				Config: domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPTLSMode: domain.SMTPTLSModeTLS},
			},
			updatedType: domain.NotificationChannelTypeEmail,
			updatedCfg:  domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 465, SMTPTLSMode: domain.SMTPTLSModeNone},
			wantErr:     ErrOriginChanged,
		},
		{
			name: "email unchanged host port and TLS allowed",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeEmail,
				Config: domain.NotificationChannelConfig{SMTPHost: "SMTP.EXAMPLE.COM.", SMTPPort: 0, SMTPTLSMode: ""},
			},
			updatedType: domain.NotificationChannelTypeEmail,
			updatedCfg:  domain.NotificationChannelConfig{SMTPHost: "smtp.example.com", SMTPPort: 587, SMTPTLSMode: domain.SMTPTLSModeStartTLS},
		},
		{
			name: "channel type change rejected",
			existing: domain.NotificationChannel{
				Type:   domain.NotificationChannelTypeWebhook,
				Config: domain.NotificationChannelConfig{WebhookURL: "https://hooks.example.com/hook"},
			},
			updatedType: domain.NotificationChannelTypeSlack,
			updatedCfg:  domain.NotificationChannelConfig{SlackChannel: "#ops"},
			wantErr:     ErrOriginChanged,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckChannelSecretOriginBinding(tc.existing, tc.updatedType, tc.updatedCfg)
			if tc.wantErr == nil && err != nil {
				t.Fatalf("expected nil error, got %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestDispatcher_TestChannelAndTestDraftChannel(t *testing.T) {
	var gotAuth string
	var gotEvent string
	srv := newTestTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotEvent = r.Header.Get("X-Theia-Event")
		w.WriteHeader(http.StatusOK)
	}))

	store := newFakeChannelStore()
	saved := domain.NotificationChannel{
		ID:              "ch-saved",
		Name:            "Saved WH",
		Type:            domain.NotificationChannelTypeWebhook,
		Enabled:         true,
		EncryptedSecret: "theia:v1:enc",
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://hooks.example.com/v1/alerts",
			WebhookMethod: "POST",
		},
	}
	store.put(saved, domain.NotificationChannelSecrets{
		WebhookAuthHeader: "Bearer saved-token",
		WebhookSecret:     "saved-hmac-secret",
	})

	d := NewDispatcher(Config{
		Store:       store,
		Resolver:    newPublicResolver("hooks.example.com"),
		DialContext: redirectDialTo(srv.Listener.Addr().String()),
	})

	res, err := d.TestChannel(context.Background(), "ch-saved")
	if err != nil || !res.OK || res.Status != TestStatusOK {
		t.Fatalf("TestChannel failed: res=%+v err=%v", res, err)
	}
	if gotAuth != "Bearer saved-token" || gotEvent != EventTypeTest {
		t.Fatalf("unexpected headers auth=%q event=%q", gotAuth, gotEvent)
	}

	if _, err := d.TestChannel(context.Background(), "missing"); !errors.Is(err, ErrChannelNotFound) {
		t.Fatalf("expected ErrChannelNotFound, got %v", err)
	}

	// Same origin draft reuses saved secret.
	gotAuth = ""
	draftRes, err := d.TestDraftChannel(context.Background(), DraftChannelTestInput{
		ChannelID: "ch-saved",
		Name:      "Saved WH",
		Type:      domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://hooks.example.com/v2/alerts",
			WebhookMethod: "POST",
		},
	})
	if err != nil || !draftRes.OK || gotAuth != "Bearer saved-token" {
		t.Fatalf("TestDraftChannel same-origin reuse failed: res=%+v err=%v auth=%q", draftRes, err, gotAuth)
	}

	// Origin change while reusing saved secret is rejected.
	_, err = d.TestDraftChannel(context.Background(), DraftChannelTestInput{
		ChannelID: "ch-saved",
		Name:      "Saved WH",
		Type:      domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://evil.example.com/v2/alerts",
			WebhookMethod: "POST",
		},
	})
	if !errors.Is(err, ErrOriginChanged) {
		t.Fatalf("expected ErrOriginChanged on webhook origin change, got %v", err)
	}

	// ClearSecret bypasses stored secret reuse (so origin change succeeds when no stored secret is reused).
	gotAuth = "not-empty"
	clearRes, err := d.TestDraftChannel(context.Background(), DraftChannelTestInput{
		ChannelID:   "ch-saved",
		Name:        "Saved WH",
		Type:        domain.NotificationChannelTypeWebhook,
		ClearSecret: true,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://hooks.example.com/v3/alerts",
			WebhookMethod: "POST",
		},
	})
	if err != nil || !clearRes.OK || gotAuth != "" {
		t.Fatalf("TestDraftChannel ClearSecret failed: res=%+v err=%v auth=%q", clearRes, err, gotAuth)
	}
}

func TestDispatcher_GracefulStartStopDrain(t *testing.T) {
	const totalJobs = 12
	var delivered atomic.Int32
	var resultsCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(5 * time.Millisecond)
		delivered.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	store := newFakeChannelStore()
	store.put(domain.NotificationChannel{
		ID:      "ch-drain",
		Name:    "Drain WH",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/drain"},
	}, domain.NotificationChannelSecrets{})

	var mu sync.Mutex
	var statuses []string
	d := NewDispatcher(Config{
		Store:                store,
		QueueCapacity:        32,
		Workers:              3,
		ShutdownDrainTimeout: 2 * time.Second,
		Resolver:             newPublicResolver("hooks.example.com"),
		DialContext:          redirectDialTo(srv.Listener.Addr().String()),
		OnDeliveryResult: func(_ context.Context, result DeliveryResult) {
			resultsCount.Add(1)
			mu.Lock()
			statuses = append(statuses, result.Status)
			mu.Unlock()
		},
	})

	d.Start()
	d.Start() // idempotent

	for i := 0; i < totalJobs; i++ {
		if !d.Enqueue(DeliveryJob{ChannelID: "ch-drain", Event: sampleEvent(EventTypeFiring, "info")}) {
			t.Fatalf("enqueue %d failed", i)
		}
	}

	d.Stop()
	d.Stop() // idempotent

	if got := int(delivered.Load()); got != totalJobs {
		t.Fatalf("delivered = %d, want %d after graceful Stop drain", got, totalJobs)
	}
	if got := int(resultsCount.Load()); got != totalJobs {
		t.Fatalf("resultsCount = %d, want %d", got, totalJobs)
	}

	// Enqueue after Stop reports dropped and returns false.
	if ok := d.Enqueue(DeliveryJob{ChannelID: "ch-drain", Event: sampleEvent(EventTypeFiring, "info")}); ok {
		t.Fatal("enqueue after Stop must return false")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(statuses) != totalJobs+1 || statuses[totalJobs] != DeliveryStatusDropped {
		t.Fatalf("expected final dropped status after Stop, got %v", statuses)
	}

	// Stop before Start is safe.
	unstarted := NewDispatcher(Config{})
	unstarted.Stop()
	unstarted.Start()
}

func TestDispatcher_StopUnderBacklogCancelsCleanlyWithoutPostCancelCallbacks(t *testing.T) {
	const totalJobs = 20
	inFlight := make(chan struct{}, 4)
	var callbacks atomic.Int32

	store := newFakeChannelStore()
	store.put(domain.NotificationChannel{
		ID:      "ch-slow",
		Name:    "Slow WH",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config:  domain.NotificationChannelConfig{WebhookURL: "http://hooks.example.com/slow"},
	}, domain.NotificationChannelSecrets{})

	d := NewDispatcher(Config{
		Store:                store,
		QueueCapacity:        32,
		Workers:              2,
		ChannelTimeout:       5 * time.Second,
		ShutdownDrainTimeout: 50 * time.Millisecond,
		Resolver:             newPublicResolver("hooks.example.com"),
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			select {
			case inFlight <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return nil, ctx.Err()
		},
		OnDeliveryResult: func(_ context.Context, _ DeliveryResult) {
			callbacks.Add(1)
		},
	})

	d.Start()
	for i := 0; i < totalJobs; i++ {
		if !d.Enqueue(DeliveryJob{ChannelID: "ch-slow", Event: sampleEvent(EventTypeFiring, "warning")}) {
			t.Fatalf("enqueue %d failed", i)
		}
	}

	// Wait until workers are actively blocked in-flight.
	<-inFlight

	start := time.Now()
	d.Stop()
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("Stop() took %s, expected prompt bounded return (<1s)", elapsed)
	}
	if got := callbacks.Load(); got != 0 {
		t.Fatalf("expected 0 post-cancel delivery callbacks, got %d", got)
	}
}

func TestErrorRedaction_NestedURLErrorAndUppercaseSlackScheme(t *testing.T) {
	// Nested *url.Error unwraps completely.
	rootCause := errors.New("connection refused")
	nested := &url.Error{
		Op:  "Post",
		URL: "https://hooks.example.com/a?token=TOPSECRET",
		Err: &url.Error{
			Op:  "Dial",
			URL: "https://hooks.example.com/a?token=TOPSECRET",
			Err: rootCause,
		},
	}
	if got := unwrapURLError(nested); !errors.Is(got, rootCause) {
		t.Fatalf("unwrapURLError(nested) = %v, want %v", got, rootCause)
	}

	// Webhook error scrubs URL, query token, auth header, and HMAC secret.
	whSecret := "hmac-super-secret-999"
	whAuth := "Bearer auth-super-secret-888"
	whToken := "query-secret-777"
	whURL := "https://hooks.example.com/notify?token=" + whToken
	dWebhook := NewDispatcher(Config{
		MaxAttempts: 1,
		Resolver:    newPublicResolver("hooks.example.com"),
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			return nil, fmt.Errorf("dial failed for %s with %s and %s", whURL, whAuth, whSecret)
		},
	})
	whRes := dWebhook.SendSync(context.Background(), domain.NotificationChannel{
		ID:   "ch-wh-redact",
		Name: "Redact WH",
		Type: domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    whURL,
			WebhookMethod: "POST",
		},
	}, domain.NotificationChannelSecrets{
		WebhookAuthHeader: whAuth,
		WebhookSecret:     whSecret,
	}, sampleEvent(EventTypeFiring, "critical"))
	if whRes.Status != DeliveryStatusFailed {
		t.Fatalf("expected failed webhook delivery, got %+v", whRes)
	}
	for _, secret := range []string{whToken, whAuth, whSecret} {
		if strings.Contains(whRes.Error, secret) {
			t.Fatalf("webhook error leaked secret %q: %s", secret, whRes.Error)
		}
	}

	// Slack error with uppercase HTTPS:// scheme scrubs both lowercased and raw URLs.
	rawSlackURL := "HTTPS://hooks.slack.com/services/T00000/B00000/SLACKSECRETTOKEN123"
	lowerSlackURL := "https://hooks.slack.com/services/T00000/B00000/SLACKSECRETTOKEN123"
	dSlack := NewDispatcher(Config{
		MaxAttempts: 1,
		Resolver:    newPublicResolver("hooks.slack.com"),
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			return nil, fmt.Errorf("dial failed for %s (raw %s)", lowerSlackURL, rawSlackURL)
		},
	})
	slackRes := dSlack.SendSync(context.Background(), domain.NotificationChannel{
		ID:   "ch-slack-redact",
		Name: "Redact Slack",
		Type: domain.NotificationChannelTypeSlack,
	}, domain.NotificationChannelSecrets{
		SlackWebhookURL: rawSlackURL,
	}, sampleEvent(EventTypeFiring, "critical"))
	if slackRes.Status != DeliveryStatusFailed {
		t.Fatalf("expected failed slack delivery, got %+v", slackRes)
	}
	if strings.Contains(slackRes.Error, "SLACKSECRETTOKEN123") {
		t.Fatalf("slack error leaked webhook URL secret: %s", slackRes.Error)
	}
}

func TestControlCharsRejectedBeforeTrimSpace(t *testing.T) {
	d := NewDispatcher(Config{
		MaxAttempts: 1,
		Resolver:    newPublicResolver("smtp.example.com", "hooks.example.com", "api.telegram.org"),
	})
	ev := sampleEvent(EventTypeFiring, "warning")

	emailCases := []struct {
		name string
		cfg  domain.NotificationChannelConfig
		sec  domain.NotificationChannelSecrets
	}{
		{
			name: "smtp_host_trailing_crlf",
			cfg: domain.NotificationChannelConfig{
				SMTPHost:    "smtp.example.com\r\n",
				SMTPPort:    587,
				SMTPFrom:    "alerts@example.com",
				SMTPTo:      []string{"noc@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeStartTLS,
			},
		},
		{
			name: "smtp_username_trailing_lf",
			cfg: domain.NotificationChannelConfig{
				SMTPHost:     "smtp.example.com",
				SMTPPort:     587,
				SMTPUsername: "alerts\n",
				SMTPFrom:     "alerts@example.com",
				SMTPTo:       []string{"noc@example.com"},
				SMTPTLSMode:  domain.SMTPTLSModeStartTLS,
			},
		},
		{
			name: "smtp_from_trailing_crlf",
			cfg: domain.NotificationChannelConfig{
				SMTPHost:    "smtp.example.com",
				SMTPPort:    587,
				SMTPFrom:    "alerts@example.com\r\n",
				SMTPTo:      []string{"noc@example.com"},
				SMTPTLSMode: domain.SMTPTLSModeStartTLS,
			},
		},
		{
			name: "smtp_to_trailing_crlf",
			cfg: domain.NotificationChannelConfig{
				SMTPHost:    "smtp.example.com",
				SMTPPort:    587,
				SMTPFrom:    "alerts@example.com",
				SMTPTo:      []string{"noc@example.com\r\n"},
				SMTPTLSMode: domain.SMTPTLSModeStartTLS,
			},
		},
		{
			name: "smtp_subject_prefix_trailing_lf",
			cfg: domain.NotificationChannelConfig{
				SMTPHost:          "smtp.example.com",
				SMTPPort:          587,
				SMTPFrom:          "alerts@example.com",
				SMTPTo:            []string{"noc@example.com"},
				SMTPSubjectPrefix: "[Theia]\r\n",
				SMTPTLSMode:       domain.SMTPTLSModeStartTLS,
			},
		},
	}
	for _, tc := range emailCases {
		t.Run(tc.name, func(t *testing.T) {
			res := d.SendSync(context.Background(), domain.NotificationChannel{
				ID:     "ch-email-crlf",
				Name:   tc.name,
				Type:   domain.NotificationChannelTypeEmail,
				Config: tc.cfg,
			}, tc.sec, ev)
			if res.Status != DeliveryStatusFailed || res.Attempts != 1 {
				t.Fatalf("%s expected immediate non-retryable failure, got %+v", tc.name, res)
			}
		})
	}

	// Webhook header key and auth header trailing CRLF rejected.
	whKeyRes := d.SendSync(context.Background(), domain.NotificationChannel{
		ID:   "ch-wh-key-crlf",
		Name: "WH Key CRLF",
		Type: domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:     "https://hooks.example.com/alerts",
			WebhookMethod:  "POST",
			WebhookHeaders: map[string]string{"X-Custom\r\n": "val"},
		},
	}, domain.NotificationChannelSecrets{}, ev)
	if whKeyRes.Status != DeliveryStatusFailed || !strings.Contains(whKeyRes.Error, "disallowed characters") {
		t.Fatalf("expected webhook header key CRLF rejection, got %+v", whKeyRes)
	}

	whAuthRes := d.SendSync(context.Background(), domain.NotificationChannel{
		ID:   "ch-wh-auth-crlf",
		Name: "WH Auth CRLF",
		Type: domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "https://hooks.example.com/alerts",
			WebhookMethod: "POST",
		},
	}, domain.NotificationChannelSecrets{WebhookAuthHeader: "Bearer tok\r\n"}, ev)
	if whAuthRes.Status != DeliveryStatusFailed || !strings.Contains(whAuthRes.Error, "disallowed characters") {
		t.Fatalf("expected webhook auth header CRLF rejection, got %+v", whAuthRes)
	}

	// Telegram bot token trailing CRLF rejected.
	tgRes := d.SendSync(context.Background(), domain.NotificationChannel{
		ID:   "ch-tg-crlf",
		Name: "TG CRLF",
		Type: domain.NotificationChannelTypeTelegram,
		Config: domain.NotificationChannelConfig{
			TelegramChatID: "-1001234567",
		},
	}, domain.NotificationChannelSecrets{TelegramBotToken: "123456:ABCDEF\r\n"}, ev)
	if tgRes.Status != DeliveryStatusFailed || !strings.Contains(tgRes.Error, "missing or invalid") {
		t.Fatalf("expected telegram token CRLF rejection, got %+v", tgRes)
	}
}

func TestTestDraftChannel_SingleSecretWebhookOriginChange(t *testing.T) {
	var gotAuth, gotSig string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotSig = r.Header.Get("X-Theia-Signature-256")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	store := newFakeChannelStore()
	store.put(domain.NotificationChannel{
		ID:      "ch-bearer-only",
		Name:    "Bearer-Only WH",
		Type:    domain.NotificationChannelTypeWebhook,
		Enabled: true,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "http://old.example.com/hook",
			WebhookMethod: "POST",
		},
	}, domain.NotificationChannelSecrets{
		WebhookAuthHeader: "Bearer old-token",
	})

	d := NewDispatcher(Config{
		Store:       store,
		Resolver:    newPublicResolver("old.example.com", "new.example.com", "evil.example.com"),
		DialContext: redirectDialTo(srv.Listener.Addr().String()),
	})

	// (a) Moving a Bearer-only webhook to a new origin with a new Bearer token (omitting unused HMAC) succeeds.
	res, err := d.TestDraftChannel(context.Background(), DraftChannelTestInput{
		ChannelID: "ch-bearer-only",
		Name:      "Bearer-Only WH",
		Type:      domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "http://new.example.com/hook",
			WebhookMethod: "POST",
		},
		Secrets: &domain.NotificationChannelSecrets{
			WebhookAuthHeader: "Bearer new-token",
		},
	})
	if err != nil || !res.OK {
		t.Fatalf("TestDraftChannel single-secret origin change failed: res=%+v err=%v", res, err)
	}
	if gotAuth != "Bearer new-token" || gotSig != "" {
		t.Fatalf("unexpected headers sent: auth=%q sig=%q", gotAuth, gotSig)
	}

	// (b) Moving that Bearer-only webhook to a new origin with only HMAC (omitting stored Bearer) rejects with ErrOriginChanged.
	gotAuth, gotSig = "", ""
	_, err = d.TestDraftChannel(context.Background(), DraftChannelTestInput{
		ChannelID: "ch-bearer-only",
		Name:      "Bearer-Only WH",
		Type:      domain.NotificationChannelTypeWebhook,
		Config: domain.NotificationChannelConfig{
			WebhookURL:    "http://evil.example.com/steal",
			WebhookMethod: "POST",
		},
		Secrets: &domain.NotificationChannelSecrets{
			WebhookSecret: "only-hmac",
		},
	})
	if !errors.Is(err, ErrOriginChanged) {
		t.Fatalf("expected ErrOriginChanged when omitting stored Bearer on new origin, got %v", err)
	}
	if gotAuth != "" || gotSig != "" {
		t.Fatalf("expected zero outbound delivery when origin change rejected, got auth=%q sig=%q", gotAuth, gotSig)
	}
}
