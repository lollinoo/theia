package domain

// This file defines the Multi-Datasource registry domain model, validation rules,
// safe public projections, and repository contract for Milestone 3 monitoring.

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// System datasource UIDs and canonical display names for bundled backends.
const (
	SystemDatasourceUIDVictoriaMetrics  = "bundled-victoriametrics"
	SystemDatasourceNameVictoriaMetrics = "VictoriaMetrics (Bundled)"
	SystemDatasourceUIDVictoriaLogs     = "bundled-victorialogs"
	SystemDatasourceNameVictoriaLogs    = "VictoriaLogs (Bundled)"
)

// DatasourceKind distinguishes metrics and logs datasources.
type DatasourceKind string

const (
	DatasourceKindMetrics DatasourceKind = "metrics"
	DatasourceKindLogs    DatasourceKind = "logs"
)

// DatasourceType identifies the wire protocol / backend dialect of a datasource.
type DatasourceType string

const (
	DatasourceTypeVictoriaMetrics DatasourceType = "victoriametrics"
	DatasourceTypePrometheus      DatasourceType = "prometheus"
	DatasourceTypeVictoriaLogs    DatasourceType = "victorialogs"
	DatasourceTypeLoki            DatasourceType = "loki"
)

// DatasourceAuthType identifies the HTTP authentication scheme for upstream queries.
type DatasourceAuthType string

const (
	DatasourceAuthNone   DatasourceAuthType = "none"
	DatasourceAuthBasic  DatasourceAuthType = "basic"
	DatasourceAuthBearer DatasourceAuthType = "bearer"
	DatasourceAuthHeader DatasourceAuthType = "header"
)

// Validation bounds for monitoring datasource fields.
const (
	DatasourceDefaultTimeoutSeconds = 15
	DatasourceMinTimeoutSeconds     = 1
	DatasourceMaxTimeoutSeconds     = 60
	DatasourceMaxNameLength         = 128
	DatasourceMaxUIDLength          = 64
	DatasourceMaxURLLength          = 2048
	DatasourceMaxUsernameLength     = 256
	DatasourceMaxCustomHeaders      = 16
	DatasourceMaxHeaderNameLength   = 128
	DatasourceMaxHeaderValueLength  = 4096
	DatasourceMaxSecretValueLength  = 4096
	DatasourceMaxOrgIDLength        = 128
)

// Sentinel errors returned by MonitoringDatasourceRepository implementations.
var (
	ErrMonitoringDatasourceNotFound        = errors.New("monitoring datasource not found")
	ErrMonitoringDatasourceConflict        = errors.New("monitoring datasource with this name or uid already exists")
	ErrMonitoringDatasourceSystemProtected = errors.New("bundled system monitoring datasource cannot be deleted or structurally modified")
)

var (
	datasourceUIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	datasourceOrgIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:@|+!-]+$`)
)

// forbiddenDatasourceHeaders lists hop-by-hop and request-smuggling headers that
// custom datasource headers must never set.
var forbiddenDatasourceHeaders = map[string]struct{}{
	"host":                {},
	"content-length":      {},
	"transfer-encoding":   {},
	"cookie":              {},
	"connection":          {},
	"keep-alive":          {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"upgrade":             {},
}

// MonitoringDatasource is the internal persisted datasource model.
// EncryptedSecret is tagged json:"-" so accidental marshaling can never expose ciphertext.
type MonitoringDatasource struct {
	ID                string                `json:"id"`
	UID               string                `json:"uid"`
	Name              string                `json:"name"`
	Kind              DatasourceKind        `json:"kind"`
	Type              DatasourceType        `json:"type"`
	URL               string                `json:"url"`
	IsSystem          bool                  `json:"is_system"`
	IsDefault         bool                  `json:"is_default"`
	AuthType          DatasourceAuthType    `json:"auth_type"`
	BasicUsername     string                `json:"basic_username"`
	CustomHeaderNames []string              `json:"custom_header_names"`
	EncryptedSecret   string                `json:"-"`
	TLSSkipVerify     bool                  `json:"tls_skip_verify"`
	TimeoutSeconds    int                   `json:"timeout_seconds"`
	Extra             DatasourceExtraConfig `json:"extra"`
	CreatedBy         *string               `json:"created_by,omitempty"`
	CreatedByUsername string                `json:"created_by_username,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
	UpdatedAt         time.Time             `json:"updated_at"`
}

// DatasourceAuthSecrets holds decrypted authentication credentials in memory only.
// Serialized as JSON into a single theia:v1: envelope in monitoring_datasources.encrypted_secret.
type DatasourceAuthSecrets struct {
	BasicPassword string            `json:"basic_password,omitempty"`
	BearerToken   string            `json:"bearer_token,omitempty"`
	CustomHeaders map[string]string `json:"custom_headers,omitempty"`
}

// DatasourceExtraConfig holds backend-specific non-secret configuration (extra_json).
type DatasourceExtraConfig struct {
	OrgID string `json:"org_id,omitempty"` // Loki X-Scope-OrgID tenant header
}

// DatasourcePublicView is the safe HTTP projection returned to API clients.
// It never contains EncryptedSecret or plaintext credentials.
type DatasourcePublicView struct {
	ID                string                `json:"id"`
	UID               string                `json:"uid"`
	Name              string                `json:"name"`
	Kind              DatasourceKind        `json:"kind"`
	Type              DatasourceType        `json:"type"`
	URL               string                `json:"url"`
	IsSystem          bool                  `json:"is_system"`
	IsDefault         bool                  `json:"is_default"`
	Configured        bool                  `json:"configured"`
	AuthType          DatasourceAuthType    `json:"auth_type"`
	BasicUsername     string                `json:"basic_username,omitempty"`
	CustomHeaderNames []string              `json:"custom_header_names"`
	HasSecret         bool                  `json:"has_secret"`
	TLSSkipVerify     bool                  `json:"tls_skip_verify"`
	TimeoutSeconds    int                   `json:"timeout_seconds"`
	Extra             DatasourceExtraConfig `json:"extra"`
	CreatedBy         *string               `json:"created_by,omitempty"`
	CreatedByUsername string                `json:"created_by_username,omitempty"`
	CreatedAt         time.Time             `json:"created_at"`
	UpdatedAt         time.Time             `json:"updated_at"`
}

// MonitoringDatasourceWrite carries a create/update payload alongside explicit secret mutation intent.
type MonitoringDatasourceWrite struct {
	Datasource  MonitoringDatasource
	Secrets     *DatasourceAuthSecrets
	ClearSecret bool
}

// MonitoringDatasourceRepository defines persistence and secret-decryption operations
// for monitoring datasources.
type MonitoringDatasourceRepository interface {
	List(ctx context.Context, kind DatasourceKind) ([]MonitoringDatasource, error)
	GetByID(ctx context.Context, id string) (*MonitoringDatasource, error)
	GetByUID(ctx context.Context, uid string) (*MonitoringDatasource, error)
	GetDefaultByKind(ctx context.Context, kind DatasourceKind) (*MonitoringDatasource, error)
	Create(ctx context.Context, input MonitoringDatasourceWrite) (*MonitoringDatasource, error)
	Update(ctx context.Context, id string, input MonitoringDatasourceWrite) (*MonitoringDatasource, error)
	SetDefault(ctx context.Context, id string) (*MonitoringDatasource, error)
	Delete(ctx context.Context, id string) error
	EnsureSystemDatasources(ctx context.Context, vmURL, vlURL string) error
	DecryptSecrets(ctx context.Context, ds *MonitoringDatasource) (DatasourceAuthSecrets, error)
}

// PublicView returns a safe API projection with no secret material and a non-nil CustomHeaderNames slice.
func (d MonitoringDatasource) PublicView() DatasourcePublicView {
	headerNames := make([]string, len(d.CustomHeaderNames))
	copy(headerNames, d.CustomHeaderNames)

	var createdBy *string
	if d.CreatedBy != nil {
		v := *d.CreatedBy
		createdBy = &v
	}

	return DatasourcePublicView{
		ID:                d.ID,
		UID:               d.UID,
		Name:              d.Name,
		Kind:              d.Kind,
		Type:              d.Type,
		URL:               d.URL,
		IsSystem:          d.IsSystem,
		IsDefault:         d.IsDefault,
		Configured:        strings.TrimSpace(d.URL) != "",
		AuthType:          d.AuthType,
		BasicUsername:     d.BasicUsername,
		CustomHeaderNames: headerNames,
		HasSecret:         strings.TrimSpace(d.EncryptedSecret) != "",
		TLSSkipVerify:     d.TLSSkipVerify,
		TimeoutSeconds:    d.TimeoutSeconds,
		Extra:             d.Extra,
		CreatedBy:         createdBy,
		CreatedByUsername: d.CreatedByUsername,
		CreatedAt:         d.CreatedAt,
		UpdatedAt:         d.UpdatedAt,
	}
}

// IsEmpty reports whether no secret fields are populated.
func (s DatasourceAuthSecrets) IsEmpty() bool {
	return s.BasicPassword == "" && s.BearerToken == "" && len(s.CustomHeaders) == 0
}

// Clone returns a deep copy so callers cannot mutate cached secret maps.
func (s DatasourceAuthSecrets) Clone() DatasourceAuthSecrets {
	cloned := DatasourceAuthSecrets{
		BasicPassword: s.BasicPassword,
		BearerToken:   s.BearerToken,
	}
	if s.CustomHeaders != nil {
		cloned.CustomHeaders = make(map[string]string, len(s.CustomHeaders))
		for k, v := range s.CustomHeaders {
			cloned.CustomHeaders[k] = v
		}
	}
	return cloned
}

// NormalizeAndValidate validates only the secret fields matching authType, strips
// unrelated fields, and returns the normalized secrets alongside sorted custom header names.
func (s DatasourceAuthSecrets) NormalizeAndValidate(authType DatasourceAuthType) (DatasourceAuthSecrets, []string, error) {
	normalizedAuth := DatasourceAuthType(strings.ToLower(strings.TrimSpace(string(authType))))
	switch normalizedAuth {
	case DatasourceAuthNone:
		return DatasourceAuthSecrets{}, []string{}, nil

	case DatasourceAuthBasic:
		if s.BasicPassword == "" {
			return DatasourceAuthSecrets{}, nil, errors.New("basic_password is required for basic auth")
		}
		if len(s.BasicPassword) > DatasourceMaxSecretValueLength {
			return DatasourceAuthSecrets{}, nil, fmt.Errorf("basic_password exceeds maximum length of %d bytes", DatasourceMaxSecretValueLength)
		}
		if containsDisallowedControlChars(s.BasicPassword) {
			return DatasourceAuthSecrets{}, nil, errors.New("basic_password contains disallowed control characters")
		}
		return DatasourceAuthSecrets{BasicPassword: s.BasicPassword}, []string{}, nil

	case DatasourceAuthBearer:
		if containsDisallowedHeaderValueChars(s.BearerToken) {
			return DatasourceAuthSecrets{}, nil, errors.New("bearer_token contains disallowed control characters")
		}
		token := strings.TrimSpace(s.BearerToken)
		if token == "" {
			return DatasourceAuthSecrets{}, nil, errors.New("bearer_token is required for bearer auth")
		}
		if len(token) > DatasourceMaxSecretValueLength {
			return DatasourceAuthSecrets{}, nil, fmt.Errorf("bearer_token exceeds maximum length of %d bytes", DatasourceMaxSecretValueLength)
		}
		if containsDisallowedBearerChars(token) {
			return DatasourceAuthSecrets{}, nil, errors.New("bearer_token contains disallowed control or whitespace characters")
		}
		return DatasourceAuthSecrets{BearerToken: token}, []string{}, nil

	case DatasourceAuthHeader:
		if len(s.CustomHeaders) == 0 {
			return DatasourceAuthSecrets{}, nil, errors.New("custom_headers is required for header auth")
		}
		if len(s.CustomHeaders) > DatasourceMaxCustomHeaders {
			return DatasourceAuthSecrets{}, nil, fmt.Errorf("custom_headers exceeds maximum of %d headers", DatasourceMaxCustomHeaders)
		}
		normalizedHeaders := make(map[string]string, len(s.CustomHeaders))
		seenLower := make(map[string]struct{}, len(s.CustomHeaders))
		names := make([]string, 0, len(s.CustomHeaders))
		for rawName, val := range s.CustomHeaders {
			name := strings.TrimSpace(rawName)
			if err := ValidateDatasourceHeaderName(name, DatasourceAuthHeader); err != nil {
				return DatasourceAuthSecrets{}, nil, err
			}
			lower := strings.ToLower(name)
			if _, exists := seenLower[lower]; exists {
				return DatasourceAuthSecrets{}, nil, fmt.Errorf("duplicate custom header %q", name)
			}
			seenLower[lower] = struct{}{}
			if val == "" {
				return DatasourceAuthSecrets{}, nil, fmt.Errorf("custom header %q value cannot be empty", name)
			}
			if len(val) > DatasourceMaxHeaderValueLength {
				return DatasourceAuthSecrets{}, nil, fmt.Errorf("custom header %q value exceeds maximum length of %d bytes", name, DatasourceMaxHeaderValueLength)
			}
			if containsDisallowedHeaderValueChars(val) {
				return DatasourceAuthSecrets{}, nil, fmt.Errorf("custom header %q value contains disallowed control characters", name)
			}
			normalizedHeaders[name] = val
			names = append(names, name)
		}
		sort.Strings(names)
		return DatasourceAuthSecrets{CustomHeaders: normalizedHeaders}, names, nil

	default:
		return DatasourceAuthSecrets{}, nil, fmt.Errorf("unsupported auth_type %q", authType)
	}
}

// Validate normalizes and validates a MonitoringDatasource before persistence.
func (d *MonitoringDatasource) Validate() error {
	if d == nil {
		return errors.New("monitoring datasource is required")
	}

	d.ID = strings.TrimSpace(d.ID)
	d.UID = strings.ToLower(strings.TrimSpace(d.UID))
	d.Name = strings.TrimSpace(d.Name)
	d.Kind = DatasourceKind(strings.ToLower(strings.TrimSpace(string(d.Kind))))
	d.Type = DatasourceType(strings.ToLower(strings.TrimSpace(string(d.Type))))
	d.URL = strings.TrimRight(strings.TrimSpace(d.URL), "/")
	d.AuthType = DatasourceAuthType(strings.ToLower(strings.TrimSpace(string(d.AuthType))))
	if d.AuthType == "" {
		d.AuthType = DatasourceAuthNone
	}
	d.BasicUsername = strings.TrimSpace(d.BasicUsername)
	d.Extra.OrgID = strings.TrimSpace(d.Extra.OrgID)
	if d.TimeoutSeconds == 0 {
		d.TimeoutSeconds = DatasourceDefaultTimeoutSeconds
	}

	if d.UID != "" {
		if len(d.UID) > DatasourceMaxUIDLength || !datasourceUIDPattern.MatchString(d.UID) {
			return fmt.Errorf("invalid datasource uid %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", d.UID)
		}
		if !d.IsSystem && strings.HasPrefix(d.UID, "bundled-") {
			return fmt.Errorf("datasource uid %q uses reserved bundled- prefix", d.UID)
		}
	}

	if d.Name == "" {
		return errors.New("datasource name is required")
	}
	if utf8.RuneCountInString(d.Name) > DatasourceMaxNameLength {
		return fmt.Errorf("datasource name exceeds maximum length of %d characters", DatasourceMaxNameLength)
	}
	if containsDisallowedControlChars(d.Name) {
		return errors.New("datasource name contains disallowed control characters")
	}

	if err := validateKindTypeMatrix(d.Kind, d.Type); err != nil {
		return err
	}

	if !d.IsSystem && d.URL == "" {
		return errors.New("datasource url is required")
	}
	if d.URL != "" {
		if err := validateDatasourceURLSyntax(d.URL); err != nil {
			return err
		}
	}

	if d.TimeoutSeconds < DatasourceMinTimeoutSeconds || d.TimeoutSeconds > DatasourceMaxTimeoutSeconds {
		return fmt.Errorf("timeout_seconds must be between %d and %d", DatasourceMinTimeoutSeconds, DatasourceMaxTimeoutSeconds)
	}

	switch d.AuthType {
	case DatasourceAuthNone, DatasourceAuthBearer, DatasourceAuthHeader:
		d.BasicUsername = ""
	case DatasourceAuthBasic:
		if d.BasicUsername == "" {
			return errors.New("basic_username is required for basic auth")
		}
		if len(d.BasicUsername) > DatasourceMaxUsernameLength {
			return fmt.Errorf("basic_username exceeds maximum length of %d bytes", DatasourceMaxUsernameLength)
		}
		if containsDisallowedControlChars(d.BasicUsername) || strings.ContainsRune(d.BasicUsername, ':') {
			return errors.New("basic_username contains disallowed characters")
		}
	default:
		return fmt.Errorf("unsupported auth_type %q", d.AuthType)
	}

	if d.AuthType != DatasourceAuthHeader {
		d.CustomHeaderNames = []string{}
	} else if len(d.CustomHeaderNames) > 0 {
		if len(d.CustomHeaderNames) > DatasourceMaxCustomHeaders {
			return fmt.Errorf("custom_header_names exceeds maximum of %d headers", DatasourceMaxCustomHeaders)
		}
		seenLower := make(map[string]struct{}, len(d.CustomHeaderNames))
		normalized := make([]string, 0, len(d.CustomHeaderNames))
		for _, rawName := range d.CustomHeaderNames {
			name := strings.TrimSpace(rawName)
			if err := ValidateDatasourceHeaderName(name, d.AuthType); err != nil {
				return err
			}
			lower := strings.ToLower(name)
			if _, exists := seenLower[lower]; exists {
				return fmt.Errorf("duplicate custom header name %q", name)
			}
			seenLower[lower] = struct{}{}
			normalized = append(normalized, name)
		}
		sort.Strings(normalized)
		d.CustomHeaderNames = normalized
	} else {
		d.CustomHeaderNames = []string{}
	}

	if err := ValidateDatasourceOrgID(d.Extra.OrgID, d.Type); err != nil {
		return err
	}

	return nil
}

// ValidateDatasourceHeaderName verifies that name is a valid RFC 7230 HTTP token,
// within length bounds, and not a forbidden hop-by-hop or conflicting auth header.
func ValidateDatasourceHeaderName(name string, authType DatasourceAuthType) error {
	if name == "" {
		return errors.New("custom header name cannot be empty")
	}
	if len(name) > DatasourceMaxHeaderNameLength {
		return fmt.Errorf("custom header name %q exceeds maximum length of %d bytes", name, DatasourceMaxHeaderNameLength)
	}
	for i := 0; i < len(name); i++ {
		if !isRFC7230TokenChar(name[i]) {
			return fmt.Errorf("custom header name %q contains invalid HTTP token character", name)
		}
	}
	lower := strings.ToLower(name)
	if _, forbidden := forbiddenDatasourceHeaders[lower]; forbidden {
		return fmt.Errorf("custom header %q is forbidden", name)
	}
	normalizedAuth := DatasourceAuthType(strings.ToLower(strings.TrimSpace(string(authType))))
	if lower == "authorization" && (normalizedAuth == DatasourceAuthBasic || normalizedAuth == DatasourceAuthBearer) {
		return fmt.Errorf("custom header %q is not allowed with %s auth", name, normalizedAuth)
	}
	return nil
}

// ValidateDatasourceOrgID verifies Loki X-Scope-OrgID tenant rules.
func ValidateDatasourceOrgID(orgID string, dsType DatasourceType) error {
	if orgID == "" {
		return nil
	}
	if dsType != DatasourceTypeLoki {
		return errors.New("extra.org_id is only supported for loki datasources")
	}
	if len(orgID) > DatasourceMaxOrgIDLength {
		return fmt.Errorf("extra.org_id exceeds maximum length of %d bytes", DatasourceMaxOrgIDLength)
	}
	if !datasourceOrgIDPattern.MatchString(orgID) {
		return errors.New("extra.org_id contains invalid characters")
	}
	for _, seg := range strings.Split(orgID, "|") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("extra.org_id cannot contain empty, '.', or '..' tenant segments")
		}
	}
	return nil
}

// SystemDatasourceUIDForKind returns the canonical bundled system datasource UID for kind.
func SystemDatasourceUIDForKind(kind DatasourceKind) string {
	switch kind {
	case DatasourceKindMetrics:
		return SystemDatasourceUIDVictoriaMetrics
	case DatasourceKindLogs:
		return SystemDatasourceUIDVictoriaLogs
	default:
		return ""
	}
}

func validateKindTypeMatrix(kind DatasourceKind, dsType DatasourceType) error {
	switch kind {
	case DatasourceKindMetrics:
		if dsType == DatasourceTypeVictoriaMetrics || dsType == DatasourceTypePrometheus {
			return nil
		}
		return fmt.Errorf("datasource type %q is not valid for kind %q", dsType, kind)
	case DatasourceKindLogs:
		if dsType == DatasourceTypeVictoriaLogs || dsType == DatasourceTypeLoki {
			return nil
		}
		return fmt.Errorf("datasource type %q is not valid for kind %q", dsType, kind)
	default:
		return fmt.Errorf("unsupported datasource kind %q", kind)
	}
}

func validateDatasourceURLSyntax(raw string) error {
	if len(raw) > DatasourceMaxURLLength {
		return fmt.Errorf("datasource url exceeds maximum length of %d bytes", DatasourceMaxURLLength)
	}
	if containsDisallowedControlChars(raw) {
		return errors.New("datasource url contains disallowed control characters")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid datasource url: %w", err)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return errors.New("datasource url must use http or https scheme")
	}
	if u.Hostname() == "" {
		return errors.New("datasource url must include a hostname")
	}
	if u.User != nil {
		return errors.New("datasource url must not embed userinfo credentials")
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawFragment != "" || strings.Contains(raw, "#") {
		return errors.New("datasource url must not include query parameters or fragments")
	}
	return nil
}

func containsDisallowedControlChars(s string) bool {
	return strings.ContainsAny(s, "\r\n\x00")
}

// containsDisallowedHeaderValueChars rejects ASCII control bytes (except HTAB) and DEL
// so persisted custom header values always pass net/http header validation.
func containsDisallowedHeaderValueChars(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return true
		}
	}
	return false
}

// containsDisallowedBearerChars rejects ASCII control bytes, whitespace, and DEL in trimmed bearer tokens.
func containsDisallowedBearerChars(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}

// isRFC7230TokenChar reports whether b is a valid HTTP token character per RFC 7230 Section 3.2.6.
func isRFC7230TokenChar(b byte) bool {
	if (b >= '0' && b <= '9') || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') {
		return true
	}
	switch b {
	case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
		return true
	default:
		return false
	}
}
