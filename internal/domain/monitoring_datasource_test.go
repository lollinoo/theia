package domain

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMonitoringDatasourceValidate_ValidDefaultsAndNormalization(t *testing.T) {
	tests := []struct {
		name     string
		input    MonitoringDatasource
		wantKind DatasourceKind
		wantType DatasourceType
		wantURL  string
		wantAuth DatasourceAuthType
		wantUID  string
		wantName string
		wantTO   int
	}{
		{
			name: "metrics victoriametrics defaults",
			input: MonitoringDatasource{
				UID:  "  VM-Main_01 ",
				Name: "  Primary VM  ",
				Kind: " METRICS ",
				Type: " VictoriaMetrics ",
				URL:  " http://vm.internal:8428/// ",
			},
			wantKind: DatasourceKindMetrics,
			wantType: DatasourceTypeVictoriaMetrics,
			wantURL:  "http://vm.internal:8428",
			wantAuth: DatasourceAuthNone,
			wantUID:  "vm-main_01",
			wantName: "Primary VM",
			wantTO:   DatasourceDefaultTimeoutSeconds,
		},
		{
			name: "metrics prometheus basic auth and timeout bounds",
			input: MonitoringDatasource{
				UID:            "prom-1",
				Name:           "Prom Edge",
				Kind:           DatasourceKindMetrics,
				Type:           DatasourceTypePrometheus,
				URL:            "https://prom.example.com/api",
				AuthType:       DatasourceAuthBasic,
				BasicUsername:  "  reader  ",
				TimeoutSeconds: DatasourceMinTimeoutSeconds,
			},
			wantKind: DatasourceKindMetrics,
			wantType: DatasourceTypePrometheus,
			wantURL:  "https://prom.example.com/api",
			wantAuth: DatasourceAuthBasic,
			wantUID:  "prom-1",
			wantName: "Prom Edge",
			wantTO:   DatasourceMinTimeoutSeconds,
		},
		{
			name: "logs victorialogs bearer auth",
			input: MonitoringDatasource{
				UID:               "vl-archive",
				Name:              "VL Archive",
				Kind:              DatasourceKindLogs,
				Type:              DatasourceTypeVictoriaLogs,
				URL:               "https://vl.example.com:9428/",
				AuthType:          " BEARER ",
				BasicUsername:     "ignored-user",
				CustomHeaderNames: []string{"X-Ignored"},
				TimeoutSeconds:    DatasourceMaxTimeoutSeconds,
			},
			wantKind: DatasourceKindLogs,
			wantType: DatasourceTypeVictoriaLogs,
			wantURL:  "https://vl.example.com:9428",
			wantAuth: DatasourceAuthBearer,
			wantUID:  "vl-archive",
			wantName: "VL Archive",
			wantTO:   DatasourceMaxTimeoutSeconds,
		},
		{
			name: "logs loki header auth with org id",
			input: MonitoringDatasource{
				UID:               "loki-tenant-a",
				Name:              "Loki Tenant A",
				Kind:              DatasourceKindLogs,
				Type:              DatasourceTypeLoki,
				URL:               "https://loki.example.com",
				AuthType:          DatasourceAuthHeader,
				CustomHeaderNames: []string{"X-Tenant-Token", "Authorization"},
				Extra:             DatasourceExtraConfig{OrgID: " tenant-1|tenant-2 "},
			},
			wantKind: DatasourceKindLogs,
			wantType: DatasourceTypeLoki,
			wantURL:  "https://loki.example.com",
			wantAuth: DatasourceAuthHeader,
			wantUID:  "loki-tenant-a",
			wantName: "Loki Tenant A",
			wantTO:   DatasourceDefaultTimeoutSeconds,
		},
		{
			name: "system datasource allows empty url and bundled prefix",
			input: MonitoringDatasource{
				UID:      SystemDatasourceUIDVictoriaMetrics,
				Name:     SystemDatasourceNameVictoriaMetrics,
				Kind:     DatasourceKindMetrics,
				Type:     DatasourceTypeVictoriaMetrics,
				URL:      "",
				IsSystem: true,
			},
			wantKind: DatasourceKindMetrics,
			wantType: DatasourceTypeVictoriaMetrics,
			wantURL:  "",
			wantAuth: DatasourceAuthNone,
			wantUID:  SystemDatasourceUIDVictoriaMetrics,
			wantName: SystemDatasourceNameVictoriaMetrics,
			wantTO:   DatasourceDefaultTimeoutSeconds,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := tc.input
			if err := ds.Validate(); err != nil {
				t.Fatalf("Validate() unexpected error = %v", err)
			}
			if ds.Kind != tc.wantKind || ds.Type != tc.wantType || ds.URL != tc.wantURL ||
				ds.AuthType != tc.wantAuth || ds.UID != tc.wantUID || ds.Name != tc.wantName ||
				ds.TimeoutSeconds != tc.wantTO {
				t.Fatalf("normalized datasource = %+v, want kind=%s type=%s url=%s auth=%s uid=%s name=%s timeout=%d",
					ds, tc.wantKind, tc.wantType, tc.wantURL, tc.wantAuth, tc.wantUID, tc.wantName, tc.wantTO)
			}
			if ds.AuthType != DatasourceAuthBasic && ds.BasicUsername != "" {
				t.Fatalf("BasicUsername = %q, want cleared for auth_type=%s", ds.BasicUsername, ds.AuthType)
			}
			if ds.AuthType != DatasourceAuthHeader && len(ds.CustomHeaderNames) != 0 {
				t.Fatalf("CustomHeaderNames = %v, want empty for auth_type=%s", ds.CustomHeaderNames, ds.AuthType)
			}
			if ds.CustomHeaderNames == nil {
				t.Fatal("CustomHeaderNames = nil, want non-nil slice")
			}
		})
	}
}

func TestMonitoringDatasourceValidate_RejectsInvalidFields(t *testing.T) {
	var nilDS *MonitoringDatasource
	if err := nilDS.Validate(); err == nil {
		t.Fatal("nil Validate() error = nil, want error")
	}

	base := func() MonitoringDatasource {
		return MonitoringDatasource{
			UID:            "valid-ds",
			Name:           "Valid DS",
			Kind:           DatasourceKindMetrics,
			Type:           DatasourceTypePrometheus,
			URL:            "https://prom.example.com",
			AuthType:       DatasourceAuthNone,
			TimeoutSeconds: 15,
		}
	}

	tests := []struct {
		name   string
		mutate func(*MonitoringDatasource)
	}{
		{
			name:   "uid leading hyphen",
			mutate: func(d *MonitoringDatasource) { d.UID = "-bad" },
		},
		{
			name:   "uid invalid dot",
			mutate: func(d *MonitoringDatasource) { d.UID = "bad.uid" },
		},
		{
			name:   "uid exceeds max length",
			mutate: func(d *MonitoringDatasource) { d.UID = strings.Repeat("a", DatasourceMaxUIDLength+1) },
		},
		{
			name:   "uid reserved bundled prefix on non-system",
			mutate: func(d *MonitoringDatasource) { d.UID = "bundled-custom"; d.IsSystem = false },
		},
		{
			name:   "name empty",
			mutate: func(d *MonitoringDatasource) { d.Name = "   " },
		},
		{
			name:   "name exceeds max rune length",
			mutate: func(d *MonitoringDatasource) { d.Name = strings.Repeat("é", DatasourceMaxNameLength+1) },
		},
		{
			name:   "name contains newline",
			mutate: func(d *MonitoringDatasource) { d.Name = "bad\nname" },
		},
		{
			name:   "name contains carriage return",
			mutate: func(d *MonitoringDatasource) { d.Name = "bad\rname" },
		},
		{
			name:   "name contains null byte",
			mutate: func(d *MonitoringDatasource) { d.Name = "bad\x00name" },
		},
		{
			name:   "unsupported kind",
			mutate: func(d *MonitoringDatasource) { d.Kind = "traces" },
		},
		{
			name:   "kind metrics with victorialogs type",
			mutate: func(d *MonitoringDatasource) { d.Kind = DatasourceKindMetrics; d.Type = DatasourceTypeVictoriaLogs },
		},
		{
			name:   "kind metrics with loki type",
			mutate: func(d *MonitoringDatasource) { d.Kind = DatasourceKindMetrics; d.Type = DatasourceTypeLoki },
		},
		{
			name:   "kind logs with prometheus type",
			mutate: func(d *MonitoringDatasource) { d.Kind = DatasourceKindLogs; d.Type = DatasourceTypePrometheus },
		},
		{
			name:   "kind logs with victoriametrics type",
			mutate: func(d *MonitoringDatasource) { d.Kind = DatasourceKindLogs; d.Type = DatasourceTypeVictoriaMetrics },
		},
		{
			name:   "non-system empty url",
			mutate: func(d *MonitoringDatasource) { d.URL = ""; d.IsSystem = false },
		},
		{
			name:   "url non-http scheme",
			mutate: func(d *MonitoringDatasource) { d.URL = "ftp://prom.example.com" },
		},
		{
			name:   "url missing hostname",
			mutate: func(d *MonitoringDatasource) { d.URL = "http://:9090" },
		},
		{
			name:   "url embeds userinfo",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://user:pass@prom.example.com" },
		},
		{
			name:   "url includes query",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://prom.example.com?token=secret" },
		},
		{
			name:   "url bare query",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://prom.example.com?" },
		},
		{
			name:   "url includes fragment",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://prom.example.com#section" },
		},
		{
			name:   "url bare fragment",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://prom.example.com#" },
		},
		{
			name:   "url control char",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://prom.example.com/a\nb" },
		},
		{
			name:   "url exceeds max length",
			mutate: func(d *MonitoringDatasource) { d.URL = "https://example.com/" + strings.Repeat("a", DatasourceMaxURLLength) },
		},
		{
			name:   "timeout negative",
			mutate: func(d *MonitoringDatasource) { d.TimeoutSeconds = -1 },
		},
		{
			name:   "timeout exceeds max",
			mutate: func(d *MonitoringDatasource) { d.TimeoutSeconds = DatasourceMaxTimeoutSeconds + 1 },
		},
		{
			name:   "unsupported auth type",
			mutate: func(d *MonitoringDatasource) { d.AuthType = "oauth2" },
		},
		{
			name:   "basic auth missing username",
			mutate: func(d *MonitoringDatasource) { d.AuthType = DatasourceAuthBasic; d.BasicUsername = "" },
		},
		{
			name:   "basic username contains colon",
			mutate: func(d *MonitoringDatasource) { d.AuthType = DatasourceAuthBasic; d.BasicUsername = "user:extra" },
		},
		{
			name:   "basic username contains control char",
			mutate: func(d *MonitoringDatasource) { d.AuthType = DatasourceAuthBasic; d.BasicUsername = "user\r\nname" },
		},
		{
			name:   "basic username exceeds max length",
			mutate: func(d *MonitoringDatasource) { d.AuthType = DatasourceAuthBasic; d.BasicUsername = strings.Repeat("u", DatasourceMaxUsernameLength+1) },
		},
		{
			name: "custom header names exceed max count",
			mutate: func(d *MonitoringDatasource) {
				d.AuthType = DatasourceAuthHeader
				names := make([]string, DatasourceMaxCustomHeaders+1)
				for i := range names {
					names[i] = fmt.Sprintf("X-H-%d", i)
				}
				d.CustomHeaderNames = names
			},
		},
		{
			name: "custom header names case-insensitive duplicate",
			mutate: func(d *MonitoringDatasource) {
				d.AuthType = DatasourceAuthHeader
				d.CustomHeaderNames = []string{"X-Api-Key", "x-api-key"}
			},
		},
		{
			name: "custom header name forbidden",
			mutate: func(d *MonitoringDatasource) {
				d.AuthType = DatasourceAuthHeader
				d.CustomHeaderNames = []string{"Host"}
			},
		},
		{
			name: "org id set on non-loki datasource",
			mutate: func(d *MonitoringDatasource) {
				d.Kind = DatasourceKindLogs
				d.Type = DatasourceTypeVictoriaLogs
				d.Extra.OrgID = "tenant-a"
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ds := base()
			tc.mutate(&ds)
			if err := ds.Validate(); err == nil {
				t.Fatalf("Validate() error = nil, want error for %s", tc.name)
			}
		})
	}
}

func TestMonitoringDatasourceValidate_MultiByteNameAtMaxAndHeaderSorting(t *testing.T) {
	ds := MonitoringDatasource{
		UID:               "hdr-sort",
		Name:              strings.Repeat("é", DatasourceMaxNameLength),
		Kind:              DatasourceKindMetrics,
		Type:              DatasourceTypeVictoriaMetrics,
		URL:               "https://vm.example.com",
		AuthType:          DatasourceAuthHeader,
		CustomHeaderNames: []string{"X-Zebra", " Authorization ", "X-Alpha"},
	}
	if err := ds.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error = %v", err)
	}
	wantHeaders := []string{"Authorization", "X-Alpha", "X-Zebra"}
	if !reflect.DeepEqual(ds.CustomHeaderNames, wantHeaders) {
		t.Fatalf("CustomHeaderNames = %v, want %v", ds.CustomHeaderNames, wantHeaders)
	}
}

func TestValidateDatasourceHeaderName(t *testing.T) {
	if err := ValidateDatasourceHeaderName("X-Custom_1!#$%&'*+-.^_`|~", DatasourceAuthHeader); err != nil {
		t.Fatalf("valid RFC 7230 header rejected: %v", err)
	}
	if err := ValidateDatasourceHeaderName("Authorization", DatasourceAuthHeader); err != nil {
		t.Fatalf("Authorization should be allowed on header auth: %v", err)
	}

	for _, auth := range []DatasourceAuthType{DatasourceAuthBasic, DatasourceAuthBearer} {
		for _, hdr := range []string{"Authorization", "authorization", "AUTHORIZATION"} {
			if err := ValidateDatasourceHeaderName(hdr, auth); err == nil {
				t.Fatalf("expected %q to be rejected with auth_type=%s", hdr, auth)
			}
		}
	}

	forbidden := []string{
		"Host", "host",
		"Content-Length",
		"Transfer-Encoding",
		"Cookie",
		"Connection",
		"Keep-Alive",
		"Proxy-Authorization",
		"TE",
		"Trailer",
		"Upgrade",
	}
	for _, hdr := range forbidden {
		if err := ValidateDatasourceHeaderName(hdr, DatasourceAuthHeader); err == nil {
			t.Fatalf("expected forbidden header %q to be rejected", hdr)
		}
	}

	invalidTokens := []string{
		"",
		"X Bad",
		"X:Bad",
		"X/Bad",
		"X-Bad\n",
		"X-Ütf8",
		strings.Repeat("X", DatasourceMaxHeaderNameLength+1),
	}
	for _, hdr := range invalidTokens {
		if err := ValidateDatasourceHeaderName(hdr, DatasourceAuthHeader); err == nil {
			t.Fatalf("expected invalid header %q to be rejected", hdr)
		}
	}
}

func TestValidateDatasourceOrgID(t *testing.T) {
	for _, valid := range []string{"", "tenant-1", "org.prod:eu|us@v1+test!_"} {
		if err := ValidateDatasourceOrgID(valid, DatasourceTypeLoki); err != nil {
			t.Fatalf("ValidateDatasourceOrgID(%q, loki) error = %v", valid, err)
		}
	}
	if err := ValidateDatasourceOrgID("", DatasourceTypeVictoriaLogs); err != nil {
		t.Fatalf("empty org_id should be allowed on victorialogs: %v", err)
	}
	for _, dsType := range []DatasourceType{DatasourceTypeVictoriaLogs, DatasourceTypePrometheus, DatasourceTypeVictoriaMetrics} {
		if err := ValidateDatasourceOrgID("tenant-a", dsType); err == nil {
			t.Fatalf("expected org_id to be rejected for type %s", dsType)
		}
	}
	for _, invalid := range []string{
		".", "..", "|", "tenant-a|", "|tenant-a", "tenant-a||tenant-b", "tenant-a|.", "tenant-a|..",
		"bad\ntenant", "bad tenant", "bad/tenant", strings.Repeat("a", DatasourceMaxOrgIDLength+1),
	} {
		if err := ValidateDatasourceOrgID(invalid, DatasourceTypeLoki); err == nil {
			t.Fatalf("expected invalid org_id %q to be rejected", invalid)
		}
	}
}

func TestDatasourceAuthSecretsNormalizeAndValidate(t *testing.T) {
	// auth_type none clears all secrets.
	got, names, err := (DatasourceAuthSecrets{
		BasicPassword: "pw",
		BearerToken:   "tok",
		CustomHeaders: map[string]string{"X-Key": "val"},
	}).NormalizeAndValidate(DatasourceAuthNone)
	if err != nil || !got.IsEmpty() || len(names) != 0 || names == nil {
		t.Fatalf("none normalize = (%+v, %#v, %v), want empty non-nil", got, names, err)
	}

	// basic keeps only BasicPassword.
	got, names, err = (DatasourceAuthSecrets{
		BasicPassword: "secret-pw",
		BearerToken:   "drop-me",
		CustomHeaders: map[string]string{"X-Drop": "val"},
	}).NormalizeAndValidate(DatasourceAuthBasic)
	if err != nil || got.BasicPassword != "secret-pw" || got.BearerToken != "" || got.CustomHeaders != nil || len(names) != 0 {
		t.Fatalf("basic normalize = (%+v, %#v, %v)", got, names, err)
	}

	// bearer trims token and drops unrelated fields.
	got, names, err = (DatasourceAuthSecrets{
		BasicPassword: "drop-me",
		BearerToken:   "  tok-123  ",
	}).NormalizeAndValidate(DatasourceAuthBearer)
	if err != nil || got.BearerToken != "tok-123" || got.BasicPassword != "" || len(names) != 0 {
		t.Fatalf("bearer normalize = (%+v, %#v, %v)", got, names, err)
	}

	// header validates, trims names, sorts names, and allows HTAB in values.
	got, names, err = (DatasourceAuthSecrets{
		BearerToken: "drop-me",
		CustomHeaders: map[string]string{
			" X-Z ":         "v2\twith-tab",
			"X-A":           "v1",
			"Authorization": "Bearer abc",
		},
	}).NormalizeAndValidate(DatasourceAuthHeader)
	if err != nil {
		t.Fatalf("header normalize unexpected error: %v", err)
	}
	wantNames := []string{"Authorization", "X-A", "X-Z"}
	if !reflect.DeepEqual(names, wantNames) {
		t.Fatalf("header names = %v, want %v", names, wantNames)
	}
	if got.BearerToken != "" || got.CustomHeaders["X-Z"] != "v2\twith-tab" {
		t.Fatalf("unexpected normalized header secrets: %+v", got)
	}

	// Error cases.
	tooManyHeaders := make(map[string]string, DatasourceMaxCustomHeaders+1)
	for i := 0; i < DatasourceMaxCustomHeaders+1; i++ {
		tooManyHeaders[fmt.Sprintf("X-Key-%d", i)] = "val"
	}
	badCases := []struct {
		name     string
		authType DatasourceAuthType
		secrets  DatasourceAuthSecrets
	}{
		{"basic empty", DatasourceAuthBasic, DatasourceAuthSecrets{}},
		{"basic control char", DatasourceAuthBasic, DatasourceAuthSecrets{BasicPassword: "a\nb"}},
		{"basic too long", DatasourceAuthBasic, DatasourceAuthSecrets{BasicPassword: strings.Repeat("p", DatasourceMaxSecretValueLength+1)}},
		{"bearer empty", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "   "}},
		{"bearer control char", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "tok\r\n"}},
		{"bearer non-crlf control char", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "tok\x01"}},
		{"bearer vertical tab", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "\x0btok"}},
		{"bearer del char", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "tok\x7f"}},
		{"bearer embedded space", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "tok 123"}},
		{"bearer embedded tab", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: "tok\t123"}},
		{"bearer too long", DatasourceAuthBearer, DatasourceAuthSecrets{BearerToken: strings.Repeat("t", DatasourceMaxSecretValueLength+1)}},
		{"header empty map", DatasourceAuthHeader, DatasourceAuthSecrets{}},
		{"header too many", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: tooManyHeaders}},
		{"header case-insensitive dup", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "1", "x-key": "2"}}},
		{"header forbidden", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"Cookie": "a=b"}}},
		{"header empty value", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": ""}}},
		{"header crlf value", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\r\nX-Inject: 1"}}},
		{"header lf value", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\nX-Inject: 1"}}},
		{"header soh control byte", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\x01v2"}}},
		{"header vtab control byte", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\x0bv2"}}},
		{"header us control byte", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\x1fv2"}}},
		{"header del byte", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": "v1\x7fv2"}}},
		{"header too long value", DatasourceAuthHeader, DatasourceAuthSecrets{CustomHeaders: map[string]string{"X-Key": strings.Repeat("v", DatasourceMaxHeaderValueLength+1)}}},
		{"unsupported auth", DatasourceAuthType("digest"), DatasourceAuthSecrets{}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := tc.secrets.NormalizeAndValidate(tc.authType); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestMonitoringDatasourcePublicViewAndSecretJSONSafety(t *testing.T) {
	createdBy := "user-123"
	now := time.Date(2026, 12, 31, 4, 0, 0, 0, time.UTC)
	ds := MonitoringDatasource{
		ID:                "ds-1",
		UID:               "vm-ext",
		Name:              "External VM",
		Kind:              DatasourceKindMetrics,
		Type:              DatasourceTypeVictoriaMetrics,
		URL:               "https://vm.example.com",
		IsSystem:          false,
		IsDefault:         true,
		AuthType:          DatasourceAuthHeader,
		CustomHeaderNames: []string{"X-API-Key"},
		EncryptedSecret:   "theia:v1:super-secret-envelope",
		TLSSkipVerify:     true,
		TimeoutSeconds:    30,
		Extra:             DatasourceExtraConfig{OrgID: ""},
		CreatedBy:         &createdBy,
		CreatedByUsername: "admin",
		CreatedAt:         now,
		UpdatedAt:         now,
	}

	view := ds.PublicView()
	if !view.Configured || !view.HasSecret {
		t.Fatalf("view configured/has_secret = (%v, %v), want (true, true)", view.Configured, view.HasSecret)
	}
	if !reflect.DeepEqual(view.CustomHeaderNames, []string{"X-API-Key"}) {
		t.Fatalf("view.CustomHeaderNames = %v", view.CustomHeaderNames)
	}
	// Mutate view copies and ensure source is unaffected.
	view.CustomHeaderNames[0] = "Mutated"
	*view.CreatedBy = "other-user"
	if ds.CustomHeaderNames[0] != "X-API-Key" || *ds.CreatedBy != "user-123" {
		t.Fatalf("PublicView did not copy slices/pointers: ds=%+v", ds)
	}

	rawView, err := json.Marshal(view)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	if strings.Contains(string(rawView), "super-secret-envelope") || strings.Contains(string(rawView), "encrypted_secret") {
		t.Fatalf("PublicView JSON leaked secret field: %s", string(rawView))
	}

	rawDS, err := json.Marshal(ds)
	if err != nil {
		t.Fatalf("marshal ds: %v", err)
	}
	if strings.Contains(string(rawDS), "super-secret-envelope") || strings.Contains(string(rawDS), "encrypted_secret") {
		t.Fatalf("MonitoringDatasource JSON leaked EncryptedSecret: %s", string(rawDS))
	}

	unconfigured := MonitoringDatasource{
		ID:                "sys-vm",
		URL:               "   ",
		EncryptedSecret:   "   ",
		CustomHeaderNames: nil,
	}
	unconfiguredView := unconfigured.PublicView()
	if unconfiguredView.Configured || unconfiguredView.HasSecret {
		t.Fatalf("unconfigured view configured/has_secret = (%v, %v), want (false, false)", unconfiguredView.Configured, unconfiguredView.HasSecret)
	}
	if unconfiguredView.CustomHeaderNames == nil || len(unconfiguredView.CustomHeaderNames) != 0 {
		t.Fatalf("unconfigured view CustomHeaderNames = %#v, want non-nil empty slice", unconfiguredView.CustomHeaderNames)
	}
}

func TestDatasourceAuthSecretsCloneIsolation(t *testing.T) {
	orig := DatasourceAuthSecrets{
		BasicPassword: "pw",
		BearerToken:   "tok",
		CustomHeaders: map[string]string{"X-Token": "alpha"},
	}
	cloned := orig.Clone()
	cloned.BasicPassword = "changed"
	cloned.CustomHeaders["X-Token"] = "beta"
	cloned.CustomHeaders["X-New"] = "gamma"

	if orig.BasicPassword != "pw" || orig.CustomHeaders["X-Token"] != "alpha" || len(orig.CustomHeaders) != 1 {
		t.Fatalf("mutating clone leaked back to original: orig=%+v", orig)
	}

	var empty DatasourceAuthSecrets
	if !empty.IsEmpty() {
		t.Fatal("empty IsEmpty() = false, want true")
	}
	emptyClone := empty.Clone()
	if emptyClone.CustomHeaders != nil {
		t.Fatalf("nil CustomHeaders clone = %#v, want nil", emptyClone.CustomHeaders)
	}
}

func TestSystemDatasourceUIDForKind(t *testing.T) {
	if got := SystemDatasourceUIDForKind(DatasourceKindMetrics); got != SystemDatasourceUIDVictoriaMetrics {
		t.Fatalf("metrics uid = %q, want %q", got, SystemDatasourceUIDVictoriaMetrics)
	}
	if got := SystemDatasourceUIDForKind(DatasourceKindLogs); got != SystemDatasourceUIDVictoriaLogs {
		t.Fatalf("logs uid = %q, want %q", got, SystemDatasourceUIDVictoriaLogs)
	}
	if got := SystemDatasourceUIDForKind("unknown"); got != "" {
		t.Fatalf("unknown uid = %q, want empty", got)
	}
}
