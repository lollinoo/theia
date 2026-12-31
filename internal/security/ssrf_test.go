package security

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type stubIPResolver struct {
	mu      sync.Mutex
	records map[string][]netip.Addr
	err     error
	calls   []string
}

func (r *stubIPResolver) LookupNetIP(_ context.Context, _ string, host string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, host)
	if r.err != nil {
		return nil, r.err
	}
	return r.records[host], nil
}

func (r *stubIPResolver) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

func TestDatasourceURLPolicies(t *testing.T) {
	ext := ExternalDatasourceURLPolicy()
	if ext.AllowLoopback || !ext.AllowPrivate || !ext.AllowEmptyPath {
		t.Fatalf("unexpected ExternalDatasourceURLPolicy: %+v", ext)
	}

	sys := SystemDatasourceURLPolicy()
	if !sys.AllowLoopback || !sys.AllowPrivate || !sys.AllowEmptyPath {
		t.Fatalf("unexpected SystemDatasourceURLPolicy: %+v", sys)
	}
}

func TestValidateIP(t *testing.T) {
	publicOnly := URLPolicy{AllowLoopback: false, AllowPrivate: false, AllowEmptyPath: true}
	external := ExternalDatasourceURLPolicy()
	system := SystemDatasourceURLPolicy()

	tests := []struct {
		name         string
		addr         netip.Addr
		allowPublic  bool
		allowExt     bool
		allowSystem  bool
		expectErrIs  error
	}{
		// Invalid & zoned
		{name: "invalid zero addr", addr: netip.Addr{}, expectErrIs: ErrBlockedHost},
		{name: "ipv6 link-local with zone", addr: netip.MustParseAddr("fe80::1%eth0"), expectErrIs: ErrBlockedHost},
		{name: "ipv6 public with zone", addr: netip.MustParseAddr("2001:db8::1%eth0"), expectErrIs: ErrBlockedHost},

		// Unconditionally blocked: unspecified / this network
		{name: "ipv4 unspecified 0.0.0.0", addr: netip.MustParseAddr("0.0.0.0"), expectErrIs: ErrBlockedHost},
		{name: "ipv4 this-network 0.1.2.3", addr: netip.MustParseAddr("0.1.2.3"), expectErrIs: ErrBlockedHost},
		{name: "ipv6 unspecified ::", addr: netip.MustParseAddr("::"), expectErrIs: ErrBlockedHost},

		// Unconditionally blocked: link-local & cloud IMDS
		{name: "aws imds ipv4", addr: netip.MustParseAddr("169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "ipv4 link-local", addr: netip.MustParseAddr("169.254.1.2"), expectErrIs: ErrBlockedHost},
		{name: "ipv6 link-local", addr: netip.MustParseAddr("fe80::1"), expectErrIs: ErrBlockedHost},
		{name: "aws ipv6 imdsv2 before AllowPrivate", addr: netip.MustParseAddr("fd00:ec2::254"), expectErrIs: ErrBlockedHost},
		{name: "alibaba imds before AllowPrivate/CGNAT", addr: netip.MustParseAddr("100.100.100.200"), expectErrIs: ErrBlockedHost},

		// Unconditionally blocked: multicast & broadcast
		{name: "ipv4 multicast", addr: netip.MustParseAddr("224.0.0.1"), expectErrIs: ErrBlockedHost},
		{name: "ipv4 multicast upper", addr: netip.MustParseAddr("239.255.255.250"), expectErrIs: ErrBlockedHost},
		{name: "ipv6 multicast", addr: netip.MustParseAddr("ff02::1"), expectErrIs: ErrBlockedHost},
		{name: "ipv4 limited broadcast", addr: netip.MustParseAddr("255.255.255.255"), expectErrIs: ErrBlockedHost},

		// IPv4-mapped IPv6 bypass attempts
		{name: "mapped aws imds", addr: netip.MustParseAddr("::ffff:169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "mapped alibaba imds", addr: netip.MustParseAddr("::ffff:100.100.100.200"), expectErrIs: ErrBlockedHost},
		{name: "mapped unspecified", addr: netip.MustParseAddr("::ffff:0.0.0.0"), expectErrIs: ErrBlockedHost},
		{name: "mapped loopback", addr: netip.MustParseAddr("::ffff:127.0.0.1"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "mapped private", addr: netip.MustParseAddr("::ffff:10.0.0.1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "mapped public", addr: netip.MustParseAddr("::ffff:8.8.8.8"), allowPublic: true, allowExt: true, allowSystem: true},

		// NAT64 64:ff9b::/96 recursive IPv4 validation
		{name: "nat64 aws imds", addr: netip.MustParseAddr("64:ff9b::169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "nat64 alibaba imds", addr: netip.MustParseAddr("64:ff9b::100.100.100.200"), expectErrIs: ErrBlockedHost},
		{name: "nat64 unspecified", addr: netip.MustParseAddr("64:ff9b::0.0.0.0"), expectErrIs: ErrBlockedHost},
		{name: "nat64 loopback", addr: netip.MustParseAddr("64:ff9b::127.0.0.1"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "nat64 private", addr: netip.MustParseAddr("64:ff9b::10.0.0.5"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "nat64 public", addr: netip.MustParseAddr("64:ff9b::8.8.8.8"), allowPublic: true, allowExt: true, allowSystem: true},

		// RFC 8215 local-use NAT64 64:ff9b:1::/48 unconditionally blocked
		{name: "local nat64 imds", addr: netip.MustParseAddr("64:ff9b:1::169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "local nat64 public", addr: netip.MustParseAddr("64:ff9b:1::8.8.8.8"), expectErrIs: ErrBlockedHost},

		// Deprecated RFC 4291 IPv4-compatible ::/96 unconditionally blocked (except ::1)
		{name: "ipv4-compatible imds", addr: netip.MustParseAddr("::169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "ipv4-compatible loopback", addr: netip.MustParseAddr("::127.0.0.1"), expectErrIs: ErrBlockedHost},
		{name: "ipv4-compatible public", addr: netip.MustParseAddr("::8.8.8.8"), expectErrIs: ErrBlockedHost},

		// RFC 2765 SIIT ::ffff:0:0:0/96 recursive IPv4 validation
		{name: "siit imds", addr: netip.MustParseAddr("::ffff:0:169.254.169.254"), expectErrIs: ErrBlockedHost},
		{name: "siit loopback", addr: netip.MustParseAddr("::ffff:0:127.0.0.1"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "siit private", addr: netip.MustParseAddr("::ffff:0:10.0.0.1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "siit public", addr: netip.MustParseAddr("::ffff:0:8.8.8.8"), allowPublic: true, allowExt: true, allowSystem: true},

		// RFC 3056 6to4 2002::/16 recursive IPv4 validation
		{name: "6to4 imds", addr: netip.MustParseAddr("2002:a9fe:a9fe::1"), expectErrIs: ErrBlockedHost},
		{name: "6to4 loopback", addr: netip.MustParseAddr("2002:7f00:0001::1"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "6to4 private", addr: netip.MustParseAddr("2002:0a00:0001::1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "6to4 public", addr: netip.MustParseAddr("2002:0808:0808::1"), allowPublic: true, allowExt: true, allowSystem: true},

		// Policy-gated: loopback
		{name: "ipv4 loopback 127.0.0.1", addr: netip.MustParseAddr("127.0.0.1"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "ipv4 loopback 127.255.255.254", addr: netip.MustParseAddr("127.255.255.254"), allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "ipv6 loopback ::1", addr: netip.MustParseAddr("::1"), allowSystem: true, expectErrIs: ErrBlockedHost},

		// Policy-gated: RFC1918, ULA, CGNAT
		{name: "rfc1918 10/8", addr: netip.MustParseAddr("10.10.10.10"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "rfc1918 172.16/12", addr: netip.MustParseAddr("172.16.0.1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "rfc1918 172.31.255.254", addr: netip.MustParseAddr("172.31.255.254"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "rfc1918 192.168/16", addr: netip.MustParseAddr("192.168.1.100"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "ipv6 ula fc00::1", addr: netip.MustParseAddr("fc00::1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "ipv6 ula fd12::1", addr: netip.MustParseAddr("fd12:3456:789a::1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "cgnat 100.64/10", addr: netip.MustParseAddr("100.64.0.1"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},
		{name: "cgnat 100.127.255.254", addr: netip.MustParseAddr("100.127.255.254"), allowExt: true, allowSystem: true, expectErrIs: ErrBlockedHost},

		// Public addresses
		{name: "public ipv4 8.8.8.8", addr: netip.MustParseAddr("8.8.8.8"), allowPublic: true, allowExt: true, allowSystem: true},
		{name: "public ipv4 adjacent to 172.16/12", addr: netip.MustParseAddr("172.32.0.1"), allowPublic: true, allowExt: true, allowSystem: true},
		{name: "public ipv4 adjacent to cgnat", addr: netip.MustParseAddr("100.128.0.1"), allowPublic: true, allowExt: true, allowSystem: true},
		{name: "public ipv6", addr: netip.MustParseAddr("2606:4700:4700::1111"), allowPublic: true, allowExt: true, allowSystem: true},
	}

	policies := []struct {
		name   string
		policy URLPolicy
		expect func(tc struct {
			name        string
			addr        netip.Addr
			allowPublic bool
			allowExt    bool
			allowSystem bool
			expectErrIs error
		}) bool
	}{
		{name: "publicOnly", policy: publicOnly, expect: func(tc struct {
			name        string
			addr        netip.Addr
			allowPublic bool
			allowExt    bool
			allowSystem bool
			expectErrIs error
		}) bool {
			return tc.allowPublic
		}},
		{name: "external", policy: external, expect: func(tc struct {
			name        string
			addr        netip.Addr
			allowPublic bool
			allowExt    bool
			allowSystem bool
			expectErrIs error
		}) bool {
			return tc.allowExt
		}},
		{name: "system", policy: system, expect: func(tc struct {
			name        string
			addr        netip.Addr
			allowPublic bool
			allowExt    bool
			allowSystem bool
			expectErrIs error
		}) bool {
			return tc.allowSystem
		}},
	}

	for _, tc := range tests {
		for _, p := range policies {
			t.Run(tc.name+"/"+p.name, func(t *testing.T) {
				err := ValidateIP(tc.addr, p.policy)
				if p.expect(tc) {
					if err != nil {
						t.Fatalf("expected allowed, got error: %v", err)
					}
					return
				}
				if err == nil {
					t.Fatalf("expected error for %s under %s policy", tc.addr, p.name)
				}
				if tc.expectErrIs != nil && !errors.Is(err, tc.expectErrIs) {
					t.Fatalf("expected errors.Is(%v), got %v", tc.expectErrIs, err)
				}
			})
		}
	}
}

func TestValidateHTTPURL(t *testing.T) {
	external := ExternalDatasourceURLPolicy()
	system := SystemDatasourceURLPolicy()
	requirePath := URLPolicy{AllowLoopback: false, AllowPrivate: true, AllowEmptyPath: false}

	validCases := []struct {
		name     string
		raw      string
		policy   URLPolicy
		wantURL  string
		wantPath string
	}{
		{
			name:     "external private host with uppercase scheme and trailing slash",
			raw:      "  HTTPS://prom.isp.local:9090/  ",
			policy:   external,
			wantURL:  "https://prom.isp.local:9090",
			wantPath: "",
		},
		{
			name:     "external subpath trailing slashes trimmed",
			raw:      "http://10.20.30.40:8428/select/0/prometheus///",
			policy:   external,
			wantURL:  "http://10.20.30.40:8428/select/0/prometheus",
			wantPath: "/select/0/prometheus",
		},
		{
			name:     "system loopback ipv4 allowed",
			raw:      "http://127.0.0.1:8428/",
			policy:   system,
			wantURL:  "http://127.0.0.1:8428",
			wantPath: "",
		},
		{
			name:     "system loopback ipv6 allowed",
			raw:      "http://[::1]:9428",
			policy:   system,
			wantURL:  "http://[::1]:9428",
			wantPath: "",
		},
		{
			name:     "system localhost allowed",
			raw:      "http://localhost:8428",
			policy:   system,
			wantURL:  "http://localhost:8428",
			wantPath: "",
		},
		{
			name:     "non-empty path accepted when AllowEmptyPath false",
			raw:      "https://prom.example.com/vm/",
			policy:   requirePath,
			wantURL:  "https://prom.example.com/vm",
			wantPath: "/vm",
		},
		{
			name:     "valid boundary ports 1 and 65535",
			raw:      "http://prom.example.com:65535",
			policy:   external,
			wantURL:  "http://prom.example.com:65535",
			wantPath: "",
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			u, err := ValidateHTTPURL(tc.raw, tc.policy)
			if err != nil {
				t.Fatalf("expected valid URL, got error: %v", err)
			}
			if u.String() != tc.wantURL {
				t.Fatalf("got URL %q, want %q", u.String(), tc.wantURL)
			}
			if u.Path != tc.wantPath {
				t.Fatalf("got Path %q, want %q", u.Path, tc.wantPath)
			}
		})
	}

	invalidCases := []struct {
		name   string
		raw    string
		policy URLPolicy
		wantIs error
	}{
		{name: "empty", raw: "", policy: external, wantIs: ErrInvalidURL},
		{name: "whitespace only", raw: "   \t  ", policy: external, wantIs: ErrInvalidURL},
		{name: "internal space", raw: "http://prom.local/my path", policy: external, wantIs: ErrInvalidURL},
		{name: "newline control char", raw: "http://prom.local\n/api", policy: external, wantIs: ErrInvalidURL},
		{name: "carriage return control char", raw: "http://prom.local\r/api", policy: external, wantIs: ErrInvalidURL},
		{name: "null byte", raw: "http://prom.local/\x00", policy: external, wantIs: ErrInvalidURL},
		{name: "del byte", raw: "http://prom.local/\x7f", policy: external, wantIs: ErrInvalidURL},
		{name: "ftp scheme", raw: "ftp://prom.local:21", policy: external, wantIs: ErrInvalidURL},
		{name: "file scheme", raw: "file:///etc/passwd", policy: external, wantIs: ErrInvalidURL},
		{name: "gopher scheme", raw: "gopher://10.0.0.1:70", policy: external, wantIs: ErrInvalidURL},
		{name: "missing scheme", raw: "prom.local:9090", policy: external, wantIs: ErrInvalidURL},
		{name: "userinfo user:pass", raw: "http://admin:secret@prom.local:9090", policy: external, wantIs: ErrInvalidURL},
		{name: "userinfo user only", raw: "http://admin@prom.local:9090", policy: external, wantIs: ErrInvalidURL},
		{name: "query string", raw: "http://prom.local:9090?token=abc", policy: external, wantIs: ErrInvalidURL},
		{name: "bare query mark", raw: "http://prom.local:9090?", policy: external, wantIs: ErrInvalidURL},
		{name: "fragment", raw: "http://prom.local:9090#section", policy: external, wantIs: ErrInvalidURL},
		{name: "bare fragment mark", raw: "http://prom.local:9090/#", policy: external, wantIs: ErrInvalidURL},
		{name: "empty hostname with port", raw: "http://:8428", policy: external, wantIs: ErrInvalidURL},
		{name: "empty hostname path only", raw: "http:///api", policy: external, wantIs: ErrInvalidURL},
		{name: "ipv6 zone id", raw: "http://[fe80::1%25eth0]:8428", policy: system, wantIs: ErrInvalidURL},
		{name: "port zero", raw: "http://prom.local:0", policy: external, wantIs: ErrInvalidURL},
		{name: "port too large", raw: "http://prom.local:65536", policy: external, wantIs: ErrInvalidURL},
		{name: "empty port with colon", raw: "http://prom.local:", policy: external, wantIs: ErrInvalidURL},
		{name: "non-numeric port", raw: "http://prom.local:abc", policy: external, wantIs: ErrInvalidURL},
		{name: "empty path rejected when disallowed", raw: "https://prom.example.com", policy: requirePath, wantIs: ErrInvalidURL},
		{name: "root slash rejected when empty path disallowed", raw: "https://prom.example.com/", policy: requirePath, wantIs: ErrInvalidURL},

		// Blocked hostnames
		{name: "gcp metadata hostname", raw: "http://metadata.google.internal", policy: system, wantIs: ErrBlockedHost},
		{name: "gcp metadata hostname uppercase with dot", raw: "http://METADATA.GOOGLE.INTERNAL.", policy: system, wantIs: ErrBlockedHost},
		{name: "gcp metadata.goog", raw: "http://metadata.goog", policy: system, wantIs: ErrBlockedHost},
		{name: "aws instance-data", raw: "http://instance-data", policy: system, wantIs: ErrBlockedHost},
		{name: "azure metadata hostname", raw: "http://metadata.azure.internal", policy: system, wantIs: ErrBlockedHost},
		{name: "external localhost blocked", raw: "http://localhost:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "external subdomain localhost blocked", raw: "http://vm.localhost:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "external localhost trailing dot blocked", raw: "http://LOCALHOST.:8428", policy: external, wantIs: ErrBlockedHost},

		// Blocked IP literals in URL
		{name: "external loopback ip", raw: "http://127.0.0.1:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "external loopback trailing dot", raw: "http://127.0.0.1.:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "imds trailing dot", raw: "http://169.254.169.254.", policy: system, wantIs: ErrBlockedHost},
		{name: "decimal ipv4 loopback", raw: "http://2130706433:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "decimal ipv4 imds", raw: "http://2852039166/latest/meta-data", policy: system, wantIs: ErrBlockedHost},
		{name: "octal ipv4 loopback", raw: "http://0177.0.0.1:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "hex ipv4 loopback", raw: "http://0x7f000001:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "hex dotted ipv4 loopback", raw: "http://0x7f.0.0.1:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "short ipv4 loopback", raw: "http://127.1:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "zero numeric host", raw: "http://0:8428", policy: system, wantIs: ErrBlockedHost},
		{name: "external ipv6 loopback", raw: "http://[::1]:8428", policy: external, wantIs: ErrBlockedHost},
		{name: "ipv4-compatible imds", raw: "http://[::169.254.169.254]", policy: system, wantIs: ErrBlockedHost},
		{name: "siit imds", raw: "http://[::ffff:0:169.254.169.254]", policy: system, wantIs: ErrBlockedHost},
		{name: "local nat64 imds", raw: "http://[64:ff9b:1::169.254.169.254]", policy: system, wantIs: ErrBlockedHost},
		{name: "6to4 imds", raw: "http://[2002:a9fe:a9fe::1]", policy: system, wantIs: ErrBlockedHost},
		{name: "aws imds ip", raw: "http://169.254.169.254/latest/meta-data", policy: system, wantIs: ErrBlockedHost},
		{name: "aws ipv6 imdsv2 ip", raw: "http://[fd00:ec2::254]/latest/meta-data", policy: system, wantIs: ErrBlockedHost},
		{name: "alibaba imds ip", raw: "http://100.100.100.200/latest/meta-data", policy: system, wantIs: ErrBlockedHost},
		{name: "mapped imds ip", raw: "http://[::ffff:169.254.169.254]", policy: system, wantIs: ErrBlockedHost},
		{name: "nat64 imds ip", raw: "http://[64:ff9b::169.254.169.254]", policy: system, wantIs: ErrBlockedHost},
		{name: "private ip when AllowPrivate false", raw: "http://10.0.0.1:9090", policy: URLPolicy{AllowEmptyPath: true}, wantIs: ErrBlockedHost},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			u, err := ValidateHTTPURL(tc.raw, tc.policy)
			if err == nil {
				t.Fatalf("expected error %v, got valid URL %v", tc.wantIs, u)
			}
			if !errors.Is(err, tc.wantIs) {
				t.Fatalf("expected errors.Is(%v), got %v", tc.wantIs, err)
			}
		})
	}

	t.Run("malformed URL does not leak embedded userinfo", func(t *testing.T) {
		_, err := ValidateHTTPURL("http://admin:supersecretpass@[::1:9090", external)
		if !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("expected ErrInvalidURL, got %v", err)
		}
		if strings.Contains(err.Error(), "supersecretpass") || strings.Contains(err.Error(), "admin") {
			t.Fatalf("ValidateHTTPURL leaked userinfo in error: %v", err)
		}
	})
}

func TestSameHTTPOrigin(t *testing.T) {
	tests := []struct {
		name string
		a    string
		b    string
		want bool
	}{
		{name: "exact match", a: "https://prom.example.test:9090", b: "https://prom.example.test:9090", want: true},
		{name: "different path same origin", a: "https://prom.example.test:9090/a", b: "https://PROM.EXAMPLE.TEST:9090/b/c", want: true},
		{name: "default https port 443", a: "https://prom.example.test", b: "https://prom.example.test:443/vm", want: true},
		{name: "default http port 80", a: "http://prom.example.test:80", b: "http://prom.example.test/api", want: true},
		{name: "scheme downgrade rejected", a: "https://prom.example.test:9090", b: "http://prom.example.test:9090", want: false},
		{name: "host change rejected", a: "https://prom.example.test:9090", b: "https://attacker.example.test:9090", want: false},
		{name: "port change rejected", a: "https://prom.example.test:9090", b: "https://prom.example.test:9091", want: false},
		{name: "non-http scheme rejected", a: "ftp://prom.example.test", b: "ftp://prom.example.test", want: false},
		{name: "empty url rejected", a: "", b: "http://prom.example.test", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := SameHTTPOrigin(tc.a, tc.b); got != tc.want {
				t.Fatalf("SameHTTPOrigin(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestNewSafeHTTPClient_TransportDefaultsAndOptions(t *testing.T) {
	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy: ExternalDatasourceURLPolicy(),
	})

	if client.Timeout != defaultHTTPClientTimeout {
		t.Fatalf("got Timeout=%v, want %v", client.Timeout, defaultHTTPClientTimeout)
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("expected *http.Transport, got %T", client.Transport)
	}
	if tr.Proxy != nil {
		t.Fatalf("expected Transport.Proxy to be nil")
	}
	if tr.TLSClientConfig == nil || tr.TLSClientConfig.MinVersion != tls.VersionTLS12 {
		t.Fatalf("expected TLS MinVersion 1.2, got %+v", tr.TLSClientConfig)
	}
	if tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("expected InsecureSkipVerify=false by default")
	}

	streamClient := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy:                SystemDatasourceURLPolicy(),
		Timeout:               5 * time.Second,
		NoClientTimeout:       true,
		ResponseHeaderTimeout: 10 * time.Second,
		TLSSkipVerify:         true,
		DisableKeepAlives:     true,
	})
	if streamClient.Timeout != 0 {
		t.Fatalf("expected Timeout=0 when NoClientTimeout=true, got %v", streamClient.Timeout)
	}
	strTr := streamClient.Transport.(*http.Transport)
	if strTr.ResponseHeaderTimeout != 10*time.Second {
		t.Fatalf("got ResponseHeaderTimeout=%v, want 10s", strTr.ResponseHeaderTimeout)
	}
	if !strTr.TLSClientConfig.InsecureSkipVerify {
		t.Fatalf("expected InsecureSkipVerify=true")
	}
	if !strTr.DisableKeepAlives {
		t.Fatalf("expected DisableKeepAlives=true")
	}
}

func TestNewSafeHTTPClient_BlocksRedirects(t *testing.T) {
	var imdsHits atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		imdsHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/secret", http.StatusFound)
	}))
	defer redirector.Close()

	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy: SystemDatasourceURLPolicy(),
	})

	resp, err := client.Get(redirector.URL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusFound {
		t.Fatalf("expected 302 response without following redirect, got %d", resp.StatusCode)
	}
	if imdsHits.Load() != 0 {
		t.Fatalf("redirect target should not have been contacted, got %d hits", imdsHits.Load())
	}
}

func TestNewSafeHTTPClient_BlocksDNSRebindingAndSplitRecords(t *testing.T) {
	tests := []struct {
		name    string
		policy  URLPolicy
		host    string
		records []netip.Addr
	}{
		{
			name:    "single imds record",
			policy:  SystemDatasourceURLPolicy(),
			host:    "rebind.example.com",
			records: []netip.Addr{netip.MustParseAddr("169.254.169.254")},
		},
		{
			name:    "single loopback under external policy",
			policy:  ExternalDatasourceURLPolicy(),
			host:    "loop.example.com",
			records: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
		},
		{
			name:   "split-record public plus imds rejected before dialing public",
			policy: ExternalDatasourceURLPolicy(),
			host:   "split.example.com",
			records: []netip.Addr{
				netip.MustParseAddr("93.184.216.34"),
				netip.MustParseAddr("169.254.169.254"),
			},
		},
		{
			name:   "split-record private plus loopback under external policy",
			policy: ExternalDatasourceURLPolicy(),
			host:   "split-loop.example.com",
			records: []netip.Addr{
				netip.MustParseAddr("10.0.0.5"),
				netip.MustParseAddr("::ffff:127.0.0.1"),
			},
		},
		{
			name:    "nat64 imds record",
			policy:  SystemDatasourceURLPolicy(),
			host:    "nat64.example.com",
			records: []netip.Addr{netip.MustParseAddr("64:ff9b::169.254.169.254")},
		},
		{
			name:    "empty dns response",
			policy:  ExternalDatasourceURLPolicy(),
			host:    "empty.example.com",
			records: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			resolver := &stubIPResolver{
				records: map[string][]netip.Addr{tc.host: tc.records},
			}
			var dialedCount atomic.Int32
			client := NewSafeHTTPClient(SafeHTTPClientOptions{
				Policy:   tc.policy,
				Resolver: resolver,
				DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
					dialedCount.Add(1)
					return nil, errors.New("should not dial")
				},
			})

			resp, err := client.Get("http://" + tc.host + ":8428/api/v1/query")
			if resp != nil {
				resp.Body.Close()
			}
			if err == nil {
				t.Fatalf("expected ErrBlockedHost, got nil")
			}
			if !errors.Is(err, ErrBlockedHost) {
				t.Fatalf("expected errors.Is(ErrBlockedHost), got %v", err)
			}
			if dialedCount.Load() != 0 {
				t.Fatalf("expected 0 dial attempts for blocked resolution, got %d", dialedCount.Load())
			}
		})
	}
}

func TestNewSafeHTTPClient_BlocksMetadataHostnameBeforeDNS(t *testing.T) {
	resolver := &stubIPResolver{
		records: map[string][]netip.Addr{
			"metadata.google.internal": {netip.MustParseAddr("8.8.8.8")},
		},
	}
	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy:   SystemDatasourceURLPolicy(),
		Resolver: resolver,
		DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
			t.Fatal("should not dial metadata hostname")
			return nil, nil
		},
	})

	resp, err := client.Get("http://metadata.google.internal/computeMetadata/v1/")
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost, got %v", err)
	}
	if resolver.callCount() != 0 {
		t.Fatalf("expected metadata hostname to be rejected before DNS lookup, got %d lookups", resolver.callCount())
	}
}

func TestNewSafeHTTPClient_DialsValidatedLiteralIPAndFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	_, srvPort, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}

	resolver := &stubIPResolver{
		records: map[string][]netip.Addr{
			"metrics.internal.test": {
				netip.MustParseAddr("10.255.255.1"),
				netip.MustParseAddr("127.0.0.1"),
			},
		},
	}

	var dialedAddrs []string
	var mu sync.Mutex
	baseDialer := &net.Dialer{Timeout: 2 * time.Second}

	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy:   SystemDatasourceURLPolicy(),
		Resolver: resolver,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			mu.Lock()
			dialedAddrs = append(dialedAddrs, addr)
			mu.Unlock()
			if strings.HasPrefix(addr, "10.255.255.1:") {
				return nil, errors.New("simulated first IP unreachable")
			}
			return baseDialer.DialContext(ctx, network, addr)
		},
	})

	resp, err := client.Get("http://metrics.internal.test:" + srvPort + "/health")
	if err != nil {
		t.Fatalf("expected successful fallback dial, got error: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want 200", resp.StatusCode)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(dialedAddrs) != 2 {
		t.Fatalf("expected 2 literal IP dial attempts, got %v", dialedAddrs)
	}
	if dialedAddrs[0] != "10.255.255.1:"+srvPort || dialedAddrs[1] != "127.0.0.1:"+srvPort {
		t.Fatalf("expected literal IP dials, got %v", dialedAddrs)
	}
}

func TestNewSafeHTTPClient_IgnoresEnvProxyBypass(t *testing.T) {
	var proxyHits atomic.Int32
	fakeProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer fakeProxy.Close()

	t.Setenv("HTTP_PROXY", fakeProxy.URL)
	t.Setenv("HTTPS_PROXY", fakeProxy.URL)
	t.Setenv("ALL_PROXY", fakeProxy.URL)

	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy: ExternalDatasourceURLPolicy(),
	})

	resp, err := client.Get("http://169.254.169.254/latest/meta-data/")
	if resp != nil {
		resp.Body.Close()
	}
	if !errors.Is(err, ErrBlockedHost) {
		t.Fatalf("expected ErrBlockedHost even with HTTP_PROXY set, got %v", err)
	}
	if proxyHits.Load() != 0 {
		t.Fatalf("proxy should never be contacted, got %d hits", proxyHits.Load())
	}
}

func TestNewSafeHTTPClient_PreservesTLSSNIWhenDialingLiteralIP(t *testing.T) {
	const targetHost = "prom.internal.test"

	cert, pool := generateSelfSignedCertForHost(t, targetHost)
	var observedSNI atomic.Value

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	tlsLn := tls.NewListener(ln, &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			observedSNI.Store(hello.ServerName)
			return &tls.Config{
				MinVersion:   tls.VersionTLS12,
				Certificates: []tls.Certificate{cert},
			}, nil
		},
	})

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}),
	}
	go func() {
		_ = srv.Serve(tlsLn)
	}()
	defer srv.Close()

	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatalf("split host port: %v", err)
	}

	resolver := &stubIPResolver{
		records: map[string][]netip.Addr{
			targetHost: {netip.MustParseAddr("127.0.0.1")},
		},
	}

	var dialedAddr atomic.Value
	baseDialer := &net.Dialer{Timeout: 2 * time.Second}
	client := NewSafeHTTPClient(SafeHTTPClientOptions{
		Policy:   SystemDatasourceURLPolicy(),
		Resolver: resolver,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialedAddr.Store(addr)
			return baseDialer.DialContext(ctx, network, addr)
		},
	})
	// Trust our ephemeral test CA while keeping full certificate hostname verification enabled.
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool

	resp, err := client.Get("https://" + targetHost + ":" + port + "/-/healthy")
	if err != nil {
		t.Fatalf("HTTPS request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("got status %d, want 200", resp.StatusCode)
	}
	if got, _ := dialedAddr.Load().(string); got != "127.0.0.1:"+port {
		t.Fatalf("expected literal IP dial 127.0.0.1:%s, got %q", port, got)
	}
	if got, _ := observedSNI.Load().(string); got != targetHost {
		t.Fatalf("expected TLS SNI %q, got %q", targetHost, got)
	}
}

func generateSelfSignedCertForHost(t *testing.T, dnsName string) (tls.Certificate, *x509.CertPool) {
	t.Helper()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: dnsName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{dnsName},
		IsCA:         true,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	x509Cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse certificate: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(x509Cert)
	return tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
		Leaf:        x509Cert,
	}, pool
}

func TestValidateWebhookURL(t *testing.T) {
	external := ExternalDatasourceURLPolicy()
	system := SystemDatasourceURLPolicy()
	requirePath := URLPolicy{AllowLoopback: false, AllowPrivate: true, AllowEmptyPath: false}

	validCases := []struct {
		name      string
		raw       string
		policy    URLPolicy
		wantURL   string
		wantPath  string
		wantQuery string
	}{
		{
			name:      "query string allowed and exact path preserved",
			raw:       "https://hooks.example.com/notify?token=abc&sig=123",
			policy:    external,
			wantURL:   "https://hooks.example.com/notify?token=abc&sig=123",
			wantPath:  "/notify",
			wantQuery: "token=abc&sig=123",
		},
		{
			name:      "trailing slash preserved without query",
			raw:       "https://hooks.example.com/webhook/v1/",
			policy:    external,
			wantURL:   "https://hooks.example.com/webhook/v1/",
			wantPath:  "/webhook/v1/",
			wantQuery: "",
		},
		{
			name:      "trailing slash preserved with query and uppercase scheme",
			raw:       "  HTTPS://10.20.30.40:8443/hook/v2/?key=val  ",
			policy:    external,
			wantURL:   "https://10.20.30.40:8443/hook/v2/?key=val",
			wantPath:  "/hook/v2/",
			wantQuery: "key=val",
		},
		{
			name:      "system loopback allowed with query",
			raw:       "http://127.0.0.1:8080/hook?env=dev",
			policy:    system,
			wantURL:   "http://127.0.0.1:8080/hook?env=dev",
			wantPath:  "/hook",
			wantQuery: "env=dev",
		},
		{
			name:      "non-empty path accepted when AllowEmptyPath false",
			raw:       "https://hooks.example.com/services/T1/B1?x=1",
			policy:    requirePath,
			wantURL:   "https://hooks.example.com/services/T1/B1?x=1",
			wantPath:  "/services/T1/B1",
			wantQuery: "x=1",
		},
	}

	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			u, err := ValidateWebhookURL(tc.raw, tc.policy)
			if err != nil {
				t.Fatalf("expected valid webhook URL, got error: %v", err)
			}
			if u.String() != tc.wantURL {
				t.Fatalf("got URL %q, want %q", u.String(), tc.wantURL)
			}
			if u.Path != tc.wantPath {
				t.Fatalf("got Path %q, want %q", u.Path, tc.wantPath)
			}
			if u.RawQuery != tc.wantQuery {
				t.Fatalf("got RawQuery %q, want %q", u.RawQuery, tc.wantQuery)
			}
		})
	}

	invalidCases := []struct {
		name   string
		raw    string
		policy URLPolicy
		wantIs error
	}{
		{name: "userinfo rejected", raw: "https://user:pass@hooks.example.com/hook?token=1", policy: external, wantIs: ErrInvalidURL},
		{name: "fragment rejected", raw: "https://hooks.example.com/hook?token=1#frag", policy: external, wantIs: ErrInvalidURL},
		{name: "bare fragment rejected", raw: "https://hooks.example.com/hook#", policy: external, wantIs: ErrInvalidURL},
		{name: "control char rejected", raw: "https://hooks.example.com/hook\n?token=1", policy: external, wantIs: ErrInvalidURL},
		{name: "ftp scheme rejected", raw: "ftp://hooks.example.com/hook?token=1", policy: external, wantIs: ErrInvalidURL},
		{name: "empty path rejected when disallowed", raw: "https://hooks.example.com/?token=1", policy: requirePath, wantIs: ErrInvalidURL},
		{name: "external loopback ip blocked", raw: "http://127.0.0.1:8080/hook?token=1", policy: external, wantIs: ErrBlockedHost},
		{name: "external localhost blocked", raw: "http://localhost:8080/hook?token=1", policy: external, wantIs: ErrBlockedHost},
		{name: "aws imds ipv4 blocked", raw: "http://169.254.169.254/latest/meta-data?x=1", policy: system, wantIs: ErrBlockedHost},
		{name: "aws imds ipv6 blocked", raw: "http://[fd00:ec2::254]/hook?x=1", policy: system, wantIs: ErrBlockedHost},
		{name: "metadata hostname blocked", raw: "http://metadata.google.internal/hook?x=1", policy: system, wantIs: ErrBlockedHost},
		{name: "decimal ipv4 loopback blocked", raw: "http://2130706433/hook?x=1", policy: external, wantIs: ErrBlockedHost},
		{name: "octal ipv4 loopback blocked", raw: "http://0177.0.0.1/hook?x=1", policy: external, wantIs: ErrBlockedHost},
		{name: "hex ipv4 loopback blocked", raw: "http://0x7f000001/hook?x=1", policy: external, wantIs: ErrBlockedHost},
		{name: "short ipv4 loopback blocked", raw: "http://127.1/hook?x=1", policy: external, wantIs: ErrBlockedHost},
	}

	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			u, err := ValidateWebhookURL(tc.raw, tc.policy)
			if err == nil {
				t.Fatalf("expected error %v, got valid URL %v", tc.wantIs, u)
			}
			if !errors.Is(err, tc.wantIs) {
				t.Fatalf("expected errors.Is(%v), got %v", tc.wantIs, err)
			}
		})
	}

	t.Run("malformed URL does not leak embedded userinfo", func(t *testing.T) {
		_, err := ValidateWebhookURL("https://admin:topsecret@[::1:443/hook?token=1", external)
		if !errors.Is(err, ErrInvalidURL) {
			t.Fatalf("expected ErrInvalidURL, got %v", err)
		}
		if strings.Contains(err.Error(), "topsecret") || strings.Contains(err.Error(), "admin") {
			t.Fatalf("ValidateWebhookURL leaked userinfo in error: %v", err)
		}
	})
}

func TestRedactURLForLog(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "strips userinfo query and fragment",
			raw:  "HTTPS://admin:secret@hooks.example.com:8443/services/T1/B1?token=xyz#section",
			want: "https://hooks.example.com:8443/services/T1/B1",
		},
		{
			name: "preserves trailing slash",
			raw:  "https://hooks.example.com/webhook/?sig=abc",
			want: "https://hooks.example.com/webhook/",
		},
		{
			name: "empty path with query",
			raw:  "https://hooks.example.com?token=secret",
			want: "https://hooks.example.com",
		},
		{
			name: "empty input",
			raw:  "   ",
			want: "[redacted-url]",
		},
		{
			name: "malformed url",
			raw:  "http://user:pass@[::1:8080/hook",
			want: "[redacted-url]",
		},
		{
			name: "missing scheme",
			raw:  "hooks.example.com/path?token=1",
			want: "[redacted-url]",
		},
		{
			name: "missing host",
			raw:  "https:///only/path?token=1",
			want: "[redacted-url]",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactURLForLog(tc.raw); got != tc.want {
				t.Fatalf("RedactURLForLog(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNewSafeDialContext(t *testing.T) {
	t.Run("rejects split-record DNS rebinding before dialing", func(t *testing.T) {
		resolver := &stubIPResolver{
			records: map[string][]netip.Addr{
				"smtp-rebind.example.com": {
					netip.MustParseAddr("93.184.216.34"),
					netip.MustParseAddr("169.254.169.254"),
				},
			},
		}
		var dialed atomic.Int32
		dial := NewSafeDialContext(SafeHTTPClientOptions{
			Policy:   ExternalDatasourceURLPolicy(),
			Resolver: resolver,
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				dialed.Add(1)
				return nil, errors.New("should not dial")
			},
		})

		conn, err := dial(context.Background(), "tcp", "smtp-rebind.example.com:587")
		if conn != nil {
			_ = conn.Close()
		}
		if !errors.Is(err, ErrBlockedHost) {
			t.Fatalf("expected ErrBlockedHost, got %v", err)
		}
		if dialed.Load() != 0 {
			t.Fatalf("expected 0 dial calls on split-record rejection, got %d", dialed.Load())
		}
	})

	t.Run("rejects IPv6 zone identifier", func(t *testing.T) {
		var dialed atomic.Int32
		dial := NewSafeDialContext(SafeHTTPClientOptions{
			Policy: SystemDatasourceURLPolicy(),
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				dialed.Add(1)
				return nil, errors.New("should not dial")
			},
		})

		for _, addr := range []string{"[fe80::1%eth0]:587", "[2001:db8::1%eth0]:443"} {
			conn, err := dial(context.Background(), "tcp", addr)
			if conn != nil {
				_ = conn.Close()
			}
			if !errors.Is(err, ErrBlockedHost) {
				t.Fatalf("addr %q: expected ErrBlockedHost, got %v", addr, err)
			}
		}
		if dialed.Load() != 0 {
			t.Fatalf("expected 0 dial calls for zoned IPv6, got %d", dialed.Load())
		}
	})

	t.Run("validates literal IP and unmaps IPv4-mapped IPv6", func(t *testing.T) {
		var dialedAddrs []string
		dial := NewSafeDialContext(SafeHTTPClientOptions{
			Policy: ExternalDatasourceURLPolicy(),
			DialContext: func(_ context.Context, _, addr string) (net.Conn, error) {
				dialedAddrs = append(dialedAddrs, addr)
				clientConn, serverConn := net.Pipe()
				_ = serverConn.Close()
				return clientConn, nil
			},
		})

		conn, err := dial(context.Background(), "tcp", "[::ffff:10.1.2.3]:587")
		if err != nil {
			t.Fatalf("expected private literal IP to dial, got %v", err)
		}
		_ = conn.Close()

		if len(dialedAddrs) != 1 || dialedAddrs[0] != "10.1.2.3:587" {
			t.Fatalf("expected unmapped literal IP dial 10.1.2.3:587, got %v", dialedAddrs)
		}

		// Loopback and IMDS literals must be blocked without invoking baseDial.
		for _, addr := range []string{"127.0.0.1:587", "169.254.169.254:80", "[::1]:587"} {
			blockedConn, blockErr := dial(context.Background(), "tcp", addr)
			if blockedConn != nil {
				_ = blockedConn.Close()
			}
			if !errors.Is(blockErr, ErrBlockedHost) {
				t.Fatalf("addr %q: expected ErrBlockedHost, got %v", addr, blockErr)
			}
		}
		if len(dialedAddrs) != 1 {
			t.Fatalf("expected blocked literal IPs not to dial, got %v", dialedAddrs)
		}
	})

	t.Run("rejects invalid host port", func(t *testing.T) {
		dial := NewSafeDialContext(SafeHTTPClientOptions{
			Policy: ExternalDatasourceURLPolicy(),
		})
		for _, addr := range []string{"no-port", ":587", "smtp.example.com:"} {
			conn, err := dial(context.Background(), "tcp", addr)
			if conn != nil {
				_ = conn.Close()
			}
			if !errors.Is(err, ErrInvalidURL) {
				t.Fatalf("addr %q: expected ErrInvalidURL, got %v", addr, err)
			}
		}
	})
}
