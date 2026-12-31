package security

// This file implements shared SSRF URL/IP validation and a DNS-rebinding-safe HTTP client.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	defaultHTTPClientTimeout   = 15 * time.Second
	defaultDialTimeout         = 5 * time.Second
	defaultTLSHandshakeTimeout = 5 * time.Second
	defaultMaxIdleConns        = 32
	defaultMaxIdleConnsPerHost = 8
	defaultIdleConnTimeout     = 60 * time.Second
)

var (
	// ErrInvalidURL indicates a syntactically invalid or disallowed HTTP(S) URL.
	ErrInvalidURL = errors.New("invalid URL")
	// ErrBlockedHost indicates a hostname or IP address rejected by SSRF policy.
	ErrBlockedHost = errors.New("blocked host address")

	// Well-known NAT64 prefix (RFC 6052) embedding an IPv4 address in the low 32 bits.
	nat64WellKnownPrefix = netip.MustParsePrefix("64:ff9b::/96")
	// RFC 2765 SIIT IPv4-translated prefix embedding an IPv4 address in the low 32 bits.
	siitTranslatedPrefix = netip.MustParsePrefix("::ffff:0:0:0/96")
	// RFC 3056 6to4 prefix embedding an IPv4 address in bytes [2:6].
	sixToFourPrefix = netip.MustParsePrefix("2002::/16")
	// Deprecated RFC 4291 IPv4-compatible IPv6 prefix (checked after :: and ::1).
	ipv4CompatiblePrefix = netip.MustParsePrefix("::/96")

	// Unconditionally blocked IP ranges regardless of URLPolicy.
	unconditionalBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),          // "This network" / unspecified IPv4
		netip.MustParsePrefix("::/128"),             // Unspecified IPv6
		netip.MustParsePrefix("64:ff9b:1::/48"),     // RFC 8215 local-use NAT64
		netip.MustParsePrefix("169.254.0.0/16"),     // IPv4 link-local & AWS/GCP/Azure IMDS
		netip.MustParsePrefix("fe80::/10"),          // IPv6 link-local
		netip.MustParsePrefix("fd00:ec2::254/128"),  // AWS IPv6 IMDSv2 (inside ULA fc00::/7)
		netip.MustParsePrefix("100.100.100.200/32"), // Alibaba Cloud IMDS (inside CGNAT 100.64.0.0/10)
		netip.MustParsePrefix("224.0.0.0/4"),        // IPv4 multicast
		netip.MustParsePrefix("ff00::/8"),           // IPv6 multicast
		netip.MustParsePrefix("255.255.255.255/32"), // Limited broadcast
	}

	// Loopback ranges gated by URLPolicy.AllowLoopback.
	loopbackPrefixes = []netip.Prefix{
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("::1/128"),
	}

	// Private and CGNAT ranges gated by URLPolicy.AllowPrivate.
	privatePrefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("100.64.0.0/10"),
	}

	// Cloud metadata hostnames always blocked regardless of URLPolicy.
	blockedMetadataHostnames = []string{
		"metadata.google.internal",
		"metadata.goog",
		"instance-data",
		"metadata.azure.internal",
	}
)

// URLPolicy configures which destination address classes are permitted by SSRF checks.
type URLPolicy struct {
	AllowLoopback  bool
	AllowPrivate   bool
	AllowEmptyPath bool
}

// ExternalDatasourceURLPolicy permits ISP/WISP RFC1918/ULA LAN hosts while blocking loopback and metadata.
func ExternalDatasourceURLPolicy() URLPolicy {
	return URLPolicy{
		AllowLoopback:  false,
		AllowPrivate:   true,
		AllowEmptyPath: true,
	}
}

// SystemDatasourceURLPolicy permits loopback and private LAN hosts for bundled VictoriaMetrics/VictoriaLogs.
func SystemDatasourceURLPolicy() URLPolicy {
	return URLPolicy{
		AllowLoopback:  true,
		AllowPrivate:   true,
		AllowEmptyPath: true,
	}
}

// ValidateHTTPURL parses and validates an HTTP(S) base URL against policy.
// It normalizes the scheme to lowercase and strips trailing slashes from the path.
func ValidateHTTPURL(raw string, policy URLPolicy) (*url.URL, error) {
	return validateHTTPURL(raw, policy, false)
}

// ValidateWebhookURL parses and validates an HTTP(S) webhook URL against policy.
// Unlike ValidateHTTPURL, it permits optional query parameters and preserves the exact path
// while enforcing all SSRF, userinfo, fragment, control-character, port, IP, and hostname checks.
func ValidateWebhookURL(raw string, policy URLPolicy) (*url.URL, error) {
	return validateHTTPURL(raw, policy, true)
}

func validateHTTPURL(raw string, policy URLPolicy, allowQuery bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty URL", ErrInvalidURL)
	}
	for _, r := range trimmed {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) {
			return nil, fmt.Errorf("%w: contains control or whitespace character", ErrInvalidURL)
		}
	}

	u, err := url.Parse(trimmed)
	if err != nil {
		// Do not echo raw url.Parse error strings, which can leak embedded userinfo.
		return nil, fmt.Errorf("%w: malformed URL", ErrInvalidURL)
	}

	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, fmt.Errorf("%w: scheme must be http or https", ErrInvalidURL)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: embedded credentials are not allowed", ErrInvalidURL)
	}
	if u.Fragment != "" || u.RawFragment != "" || strings.Contains(trimmed, "#") {
		if !allowQuery {
			return nil, fmt.Errorf("%w: query and fragment are not allowed", ErrInvalidURL)
		}
		return nil, fmt.Errorf("%w: fragment is not allowed", ErrInvalidURL)
	}
	if !allowQuery && (u.RawQuery != "" || u.ForceQuery) {
		return nil, fmt.Errorf("%w: query and fragment are not allowed", ErrInvalidURL)
	}

	host := u.Hostname()
	if host == "" {
		return nil, fmt.Errorf("%w: missing hostname", ErrInvalidURL)
	}
	if strings.Contains(host, "%") {
		return nil, fmt.Errorf("%w: IPv6 zone identifier is not allowed", ErrInvalidURL)
	}
	if strings.HasSuffix(u.Host, ":") {
		return nil, fmt.Errorf("%w: empty port", ErrInvalidURL)
	}
	if portStr := u.Port(); portStr != "" {
		port, convErr := strconv.Atoi(portStr)
		if convErr != nil || port < 1 || port > 65535 {
			return nil, fmt.Errorf("%w: invalid port %q", ErrInvalidURL, portStr)
		}
	}

	if !policy.AllowEmptyPath && (u.Path == "" || u.Path == "/") {
		return nil, fmt.Errorf("%w: path is required", ErrInvalidURL)
	}

	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		if err := ValidateIP(addr, policy); err != nil {
			return nil, err
		}
	} else {
		if err := validateHostname(host, policy); err != nil {
			return nil, err
		}
	}

	u.Scheme = scheme
	if !allowQuery {
		u.Path = strings.TrimRight(u.Path, "/")
		if u.RawPath != "" {
			u.RawPath = strings.TrimRight(u.RawPath, "/")
		}
	}
	return u, nil
}

// RedactURLForLog returns scheme://host/path without userinfo, query parameters, or fragments.
// It returns "[redacted-url]" when raw cannot be parsed as a URL with scheme and host.
func RedactURLForLog(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "[redacted-url]"
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "[redacted-url]"
	}
	return strings.ToLower(u.Scheme) + "://" + u.Host + u.EscapedPath()
}

// ValidateIP checks whether addr is permitted under policy.
// It always unmaps IPv4-mapped IPv6 addresses, recursively checks NAT64 64:ff9b::/96,
// SIIT ::ffff:0:0:0/96, and 6to4 2002::/16 embedded IPv4 addresses, blocks deprecated ::/96
// and RFC 8215 64:ff9b:1::/48, and enforces cloud metadata/link-local blocks before AllowPrivate.
func ValidateIP(addr netip.Addr, policy URLPolicy) error {
	if !addr.IsValid() || addr.Zone() != "" {
		return fmt.Errorf("%w: invalid or zoned IP address", ErrBlockedHost)
	}

	addr = addr.Unmap()

	if nat64WellKnownPrefix.Contains(addr) || siitTranslatedPrefix.Contains(addr) {
		raw := addr.As16()
		embeddedV4 := netip.AddrFrom4([4]byte{raw[12], raw[13], raw[14], raw[15]})
		return ValidateIP(embeddedV4, policy)
	}
	if sixToFourPrefix.Contains(addr) {
		raw := addr.As16()
		embeddedV4 := netip.AddrFrom4([4]byte{raw[2], raw[3], raw[4], raw[5]})
		return ValidateIP(embeddedV4, policy)
	}

	if addr.IsUnspecified() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() {
		return fmt.Errorf("%w: %s is in a blocked range", ErrBlockedHost, addr)
	}
	for _, prefix := range unconditionalBlockedPrefixes {
		if prefix.Contains(addr) {
			return fmt.Errorf("%w: %s is in a blocked range", ErrBlockedHost, addr)
		}
	}

	if addr.IsLoopback() || containsAnyPrefix(addr, loopbackPrefixes) {
		if !policy.AllowLoopback {
			return fmt.Errorf("%w: loopback address %s is not allowed", ErrBlockedHost, addr)
		}
		return nil
	}

	if ipv4CompatiblePrefix.Contains(addr) {
		return fmt.Errorf("%w: %s is in a blocked range", ErrBlockedHost, addr)
	}

	if containsAnyPrefix(addr, privatePrefixes) {
		if !policy.AllowPrivate {
			return fmt.Errorf("%w: private address %s is not allowed", ErrBlockedHost, addr)
		}
		return nil
	}

	return nil
}

// SameHTTPOrigin reports whether two HTTP(S) URLs share the same normalized origin
// (lowercased scheme, lowercased hostname, and effective port 80 for http / 443 for https).
func SameHTTPOrigin(rawA, rawB string) bool {
	schemeA, hostA, portA, okA := normalizedHTTPOrigin(rawA)
	schemeB, hostB, portB, okB := normalizedHTTPOrigin(rawB)
	if !okA || !okB {
		return false
	}
	return schemeA == schemeB && hostA == hostB && portA == portB
}

func normalizedHTTPOrigin(raw string) (scheme, host, port string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", false
	}
	host = strings.ToLower(strings.TrimRight(u.Hostname(), "."))
	if host == "" {
		return "", "", "", false
	}
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		host = addr.Unmap().String()
	}
	port = u.Port()
	if port == "" {
		if scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return scheme, host, port, true
}

func validateHostname(host string, policy URLPolicy) error {
	normalized := strings.TrimRight(strings.ToLower(strings.TrimSpace(host)), ".")
	if normalized == "" {
		return fmt.Errorf("%w: empty hostname", ErrInvalidURL)
	}

	// Re-check IP literals after stripping trailing dots (e.g. 127.0.0.1., 169.254.169.254.).
	if addr, parseErr := netip.ParseAddr(normalized); parseErr == nil {
		return ValidateIP(addr, policy)
	}

	// Reject non-canonical numeric/octal/hex/short IPv4 literals (e.g. 2130706433, 0177.0.0.1,
	// 0x7f000001, 0x7f.0.0.1, 127.1, 0) where all labels or the final label are numeric/0x-hex.
	labels := strings.Split(normalized, ".")
	allNumeric := true
	for _, label := range labels {
		if label == "" {
			return fmt.Errorf("%w: empty hostname label", ErrInvalidURL)
		}
		if !isNumericOrHexLabel(label) {
			allNumeric = false
		}
	}
	if allNumeric || isNumericOrHexLabel(labels[len(labels)-1]) {
		return fmt.Errorf("%w: non-canonical numeric host %q is not allowed", ErrBlockedHost, host)
	}

	for _, blocked := range blockedMetadataHostnames {
		if normalized == blocked || strings.HasSuffix(normalized, "."+blocked) {
			return fmt.Errorf("%w: metadata hostname %q is not allowed", ErrBlockedHost, host)
		}
	}

	if !policy.AllowLoopback && (normalized == "localhost" || strings.HasSuffix(normalized, ".localhost")) {
		return fmt.Errorf("%w: loopback hostname %q is not allowed", ErrBlockedHost, host)
	}

	return nil
}

func isNumericOrHexLabel(label string) bool {
	if label == "" {
		return false
	}
	if strings.HasPrefix(label, "0x") {
		if len(label) <= 2 {
			return false
		}
		for i := 2; i < len(label); i++ {
			c := label[i]
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
		return true
	}
	for i := 0; i < len(label); i++ {
		if label[i] < '0' || label[i] > '9' {
			return false
		}
	}
	return true
}

func containsAnyPrefix(addr netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// IPResolver resolves hostnames into IP addresses for SSRF-checked dialing.
type IPResolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// SafeHTTPClientOptions configures an SSRF-hardened http.Client.
type SafeHTTPClientOptions struct {
	Policy                URLPolicy
	Timeout               time.Duration
	NoClientTimeout       bool
	DialTimeout           time.Duration
	TLSHandshakeTimeout   time.Duration
	ResponseHeaderTimeout time.Duration
	TLSSkipVerify         bool
	DisableKeepAlives     bool
	MaxIdleConns          int
	MaxIdleConnsPerHost   int
	IdleConnTimeout       time.Duration
	Resolver              IPResolver
	DialContext           func(ctx context.Context, network, addr string) (net.Conn, error)
}

// NewSafeDialContext returns a DialContext function that validates literal IPs,
// hostnames, and every resolved DNS record against opts.Policy before dialing.
func NewSafeDialContext(opts SafeHTTPClientOptions) func(ctx context.Context, network, addr string) (net.Conn, error) {
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultDialTimeout
	}

	resolver := opts.Resolver
	if resolver == nil {
		resolver = net.DefaultResolver
	}

	baseDial := opts.DialContext
	if baseDial == nil {
		dialer := &net.Dialer{
			Timeout:   dialTimeout,
			KeepAlive: 30 * time.Second,
		}
		baseDial = dialer.DialContext
	}

	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
		}
		if host == "" || port == "" {
			return nil, fmt.Errorf("%w: missing host or port", ErrInvalidURL)
		}
		if strings.Contains(host, "%") {
			return nil, fmt.Errorf("%w: IPv6 zone identifier is not allowed", ErrBlockedHost)
		}

		if ip, parseErr := netip.ParseAddr(host); parseErr == nil {
			if err := ValidateIP(ip, opts.Policy); err != nil {
				return nil, err
			}
			return baseDial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		}

		if err := validateHostname(host, opts.Policy); err != nil {
			return nil, err
		}

		ips, err := resolver.LookupNetIP(ctx, "ip", host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("%w: no IP addresses resolved for %q", ErrBlockedHost, host)
		}

		// Validate every resolved IP before dialing any of them to block split-record DNS rebinding.
		validated := make([]netip.Addr, 0, len(ips))
		for _, ip := range ips {
			if err := ValidateIP(ip, opts.Policy); err != nil {
				return nil, err
			}
			validated = append(validated, ip.Unmap())
		}

		var lastErr error
		for _, ip := range validated {
			conn, dialErr := baseDial(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
			if ctx.Err() != nil {
				break
			}
		}
		return nil, lastErr
	}
}

// NewSafeHTTPClient builds an http.Client that blocks DNS rebinding, HTTP proxy bypasses,
// and 3xx redirect SSRF while preserving TLS SNI and certificate verification.
func NewSafeHTTPClient(opts SafeHTTPClientOptions) *http.Client {
	clientTimeout := opts.Timeout
	if opts.NoClientTimeout {
		clientTimeout = 0
	} else if clientTimeout <= 0 {
		clientTimeout = defaultHTTPClientTimeout
	}

	tlsHandshakeTimeout := opts.TLSHandshakeTimeout
	if tlsHandshakeTimeout <= 0 {
		tlsHandshakeTimeout = defaultTLSHandshakeTimeout
	}

	maxIdleConns := opts.MaxIdleConns
	if maxIdleConns <= 0 {
		maxIdleConns = defaultMaxIdleConns
	}

	maxIdleConnsPerHost := opts.MaxIdleConnsPerHost
	if maxIdleConnsPerHost <= 0 {
		maxIdleConnsPerHost = defaultMaxIdleConnsPerHost
	}

	idleConnTimeout := opts.IdleConnTimeout
	if idleConnTimeout <= 0 {
		idleConnTimeout = defaultIdleConnTimeout
	}

	transport := &http.Transport{
		Proxy:                 nil, // Explicitly disable environment proxies to prevent SSRF bypass.
		DialContext:           NewSafeDialContext(opts),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          maxIdleConns,
		MaxIdleConnsPerHost:   maxIdleConnsPerHost,
		IdleConnTimeout:       idleConnTimeout,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: opts.ResponseHeaderTimeout,
		DisableKeepAlives:     opts.DisableKeepAlives,
		TLSClientConfig: &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: opts.TLSSkipVerify,
		},
	}

	return &http.Client{
		Transport: transport,
		Timeout:   clientTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
