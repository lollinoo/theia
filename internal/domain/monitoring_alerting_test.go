package domain

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"
)

func floatPtr(v float64) *float64 { return &v }
func strPtr(v string) *string     { return &v }
func int64Ptr(v int64) *int64     { return &v }

func TestNotificationChannel_JSONNeverExposesEncryptedSecret(t *testing.T) {
	ch := NotificationChannel{
		ID:              "ch-1",
		Name:            "NOC Webhook",
		Type:            NotificationChannelTypeWebhook,
		Enabled:         true,
		Config:          NotificationChannelConfig{WebhookURL: "https://hooks.example.com/alert?token=1"},
		EncryptedSecret: "theia:v1:super-secret-ciphertext",
	}

	raw, err := json.Marshal(ch)
	if err != nil {
		t.Fatalf("json.Marshal(NotificationChannel) error = %v", err)
	}
	if strings.Contains(string(raw), "super-secret-ciphertext") || strings.Contains(string(raw), "encrypted_secret") {
		t.Fatalf("NotificationChannel JSON leaked secret: %s", string(raw))
	}

	pub := ch.PublicView()
	if !pub.HasSecret {
		t.Fatal("PublicView().HasSecret = false, want true")
	}
	pubRaw, err := json.Marshal(pub)
	if err != nil {
		t.Fatalf("json.Marshal(NotificationChannelPublicView) error = %v", err)
	}
	if strings.Contains(string(pubRaw), "super-secret-ciphertext") {
		t.Fatalf("NotificationChannelPublicView JSON leaked secret: %s", string(pubRaw))
	}

	summary := ch.SummaryView()
	if summary.ID != ch.ID || summary.Name != ch.Name || summary.Type != ch.Type || summary.Enabled != ch.Enabled {
		t.Fatalf("SummaryView() = %+v, want matching summary fields", summary)
	}
}

func TestNotificationChannel_Validate_Webhook(t *testing.T) {
	ch := NotificationChannel{
		Name: "  Ops Webhook  ",
		Type: NotificationChannelTypeWebhook,
		Config: NotificationChannelConfig{
			WebhookURL: "https://hooks.example.com/v1/notify?env=prod&team=noc",
			WebhookHeaders: map[string]string{
				"X-Custom-Source": "theia",
			},
			// Stale fields from other channel types must be stripped.
			SMTPHost:       "smtp.example.com",
			TelegramChatID: "12345",
			SlackChannel:   "#alerts",
		},
	}
	if err := ch.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if ch.Name != "Ops Webhook" {
		t.Fatalf("Name = %q, want trimmed", ch.Name)
	}
	if ch.Config.WebhookMethod != "POST" {
		t.Fatalf("WebhookMethod = %q, want POST", ch.Config.WebhookMethod)
	}
	if ch.Config.SMTPHost != "" || ch.Config.TelegramChatID != "" || ch.Config.SlackChannel != "" {
		t.Fatalf("expected cross-type config fields stripped, got %+v", ch.Config)
	}

	invalidCases := []struct {
		name string
		cfg  NotificationChannelConfig
	}{
		{name: "missing url", cfg: NotificationChannelConfig{}},
		{name: "bad scheme", cfg: NotificationChannelConfig{WebhookURL: "ftp://hooks.example.com/a"}},
		{name: "userinfo", cfg: NotificationChannelConfig{WebhookURL: "https://user:pass@hooks.example.com/a"}},
		{name: "fragment", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a#frag"}},
		{name: "control char", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a\r\n"}},
		{name: "bad method", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookMethod: "DELETE"}},
		{name: "forbidden Authorization header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"Authorization": "Bearer x"}}},
		{name: "forbidden Host header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"Host": "evil.example"}}},
		{name: "forbidden Content-Type header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"Content-Type": "text/plain"}}},
		{name: "forbidden X-Theia-Signature-256 header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"X-Theia-Signature-256": "sha256=deadbeef"}}},
		{name: "forbidden X-Theia-Event header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"X-Theia-Event": "custom"}}},
		{name: "forbidden User-Agent header", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"User-Agent": "Custom/1.0"}}},
		{name: "trailing CRLF in webhook header name", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"X-Custom\r\n": "ok"}}},
		{name: "trailing CRLF in webhook header value", cfg: NotificationChannelConfig{WebhookURL: "https://hooks.example.com/a", WebhookHeaders: map[string]string{"X-Custom": "ok\r\n"}}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			bad := NotificationChannel{Name: "Bad", Type: NotificationChannelTypeWebhook, Config: tc.cfg}
			if err := bad.Validate(); err == nil {
				t.Fatalf("Validate() = nil, want error for %s", tc.name)
			}
		})
	}

	// Trailing CRLF in webhook secrets must be rejected before TrimSpace.
	if _, err := (NotificationChannelSecrets{WebhookAuthHeader: "Bearer tok\r\n"}).NormalizeAndValidate(NotificationChannelTypeWebhook); err == nil {
		t.Fatal("webhook_auth_header with trailing CRLF passed")
	}
	if _, err := (NotificationChannelSecrets{WebhookSecret: "secret\r\n"}).NormalizeAndValidate(NotificationChannelTypeWebhook); err == nil {
		t.Fatal("webhook_secret with trailing CRLF passed")
	}
}

func TestNotificationChannel_Validate_EmailAndSecrets(t *testing.T) {
	ch := NotificationChannel{
		Name: "NOC Email",
		Type: NotificationChannelTypeEmail,
		Config: NotificationChannelConfig{
			SMTPHost:     "smtp.example.com",
			SMTPUsername: "alerts@example.com",
			SMTPFrom:     "Theia Alerts <alerts@example.com>",
			SMTPTo:       []string{"noc@example.com", "NOC@example.com", "oncall@example.com"},
		},
	}
	if err := ch.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if ch.Config.SMTPPort != SMTPDefaultPort {
		t.Fatalf("SMTPPort = %d, want %d", ch.Config.SMTPPort, SMTPDefaultPort)
	}
	if ch.Config.SMTPTLSMode != SMTPTLSModeStartTLS {
		t.Fatalf("SMTPTLSMode = %q, want %q", ch.Config.SMTPTLSMode, SMTPTLSModeStartTLS)
	}
	if len(ch.Config.SMTPTo) != 2 {
		t.Fatalf("SMTPTo = %v, want deduped 2 recipients", ch.Config.SMTPTo)
	}

	// Forbid smtp_username when smtp_tls_mode == "none".
	noTLSWithUser := NotificationChannel{
		Name: "Plain SMTP",
		Type: NotificationChannelTypeEmail,
		Config: NotificationChannelConfig{
			SMTPHost:     "smtp.internal",
			SMTPPort:     25,
			SMTPTLSMode:  SMTPTLSModeNone,
			SMTPUsername: "user",
			SMTPFrom:     "alerts@example.com",
			SMTPTo:       []string{"noc@example.com"},
		},
	}
	if err := noTLSWithUser.Validate(); err == nil {
		t.Fatal("Validate() = nil, want error when smtp_username set with smtp_tls_mode=none")
	}

	// Forbid smtp_password when smtp_tls_mode == "none".
	sec := NotificationChannelSecrets{SMTPPassword: "secret-password"}
	if err := sec.ValidateWithConfig(NotificationChannelTypeEmail, NotificationChannelConfig{SMTPTLSMode: SMTPTLSModeNone}); err == nil {
		t.Fatal("ValidateWithConfig() = nil, want error when smtp_password set with smtp_tls_mode=none")
	}

	// Reject trailing CRLF on all SMTP email fields before TrimSpace.
	baseEmailCfg := NotificationChannelConfig{
		SMTPHost:          "smtp.example.com",
		SMTPPort:          587,
		SMTPUsername:      "alerts@example.com",
		SMTPFrom:          "alerts@example.com",
		SMTPTo:            []string{"noc@example.com"},
		SMTPTLSMode:       SMTPTLSModeStartTLS,
		SMTPSubjectPrefix: "[Theia]",
	}
	crlfEmailCases := []struct {
		name   string
		mutate func(*NotificationChannelConfig)
	}{
		{name: "smtp_host trailing CRLF", mutate: func(c *NotificationChannelConfig) { c.SMTPHost = "smtp.example.com\r\n" }},
		{name: "smtp_username trailing CRLF", mutate: func(c *NotificationChannelConfig) { c.SMTPUsername = "alerts@example.com\r\n" }},
		{name: "smtp_from trailing CRLF", mutate: func(c *NotificationChannelConfig) { c.SMTPFrom = "alerts@example.com\r\n" }},
		{name: "smtp_to trailing CRLF", mutate: func(c *NotificationChannelConfig) { c.SMTPTo = []string{"noc@example.com\r\n"} }},
		{name: "smtp_subject_prefix trailing CRLF", mutate: func(c *NotificationChannelConfig) { c.SMTPSubjectPrefix = "[Theia]\r\n" }},
	}
	for _, tc := range crlfEmailCases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseEmailCfg.Clone()
			tc.mutate(&cfg)
			bad := NotificationChannel{Name: "Bad Email", Type: NotificationChannelTypeEmail, Config: cfg}
			if err := bad.Validate(); err == nil {
				t.Fatalf("Validate() = nil, want error for %s", tc.name)
			}
		})
	}
}

func TestNotificationChannel_Validate_TelegramAndSlackSecrets(t *testing.T) {
	tg := NotificationChannel{
		Name: "NOC Telegram",
		Type: NotificationChannelTypeTelegram,
		Config: NotificationChannelConfig{
			TelegramChatID:     "-1001234567890",
			TelegramThreadID:   int64Ptr(42),
			TelegramAPIBaseURL: "https://tg-proxy.internal/",
		},
	}
	if err := tg.Validate(); err != nil {
		t.Fatalf("Telegram Validate() error = %v", err)
	}
	if tg.Config.TelegramAPIBaseURL != "https://tg-proxy.internal" {
		t.Fatalf("TelegramAPIBaseURL = %q, want trailing slash trimmed", tg.Config.TelegramAPIBaseURL)
	}

	// Telegram API base forbids query strings.
	tgBadQuery := tg
	tgBadQuery.Config.TelegramAPIBaseURL = "https://tg-proxy.internal?k=v"
	if err := tgBadQuery.Validate(); err == nil {
		t.Fatal("Telegram Validate() = nil, want error for query string on telegram_api_base_url")
	}

	// Telegram chat_id and bot token reject trailing CRLF before TrimSpace.
	tgCRLFChat := tg
	tgCRLFChat.Config.TelegramChatID = "-1001234567890\r\n"
	if err := tgCRLFChat.Validate(); err == nil {
		t.Fatal("telegram_chat_id with trailing CRLF passed")
	}

	// Telegram bot token validation.
	if _, err := (NotificationChannelSecrets{TelegramBotToken: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ12345"}).NormalizeAndValidate(NotificationChannelTypeTelegram); err != nil {
		t.Fatalf("valid telegram bot token failed: %v", err)
	}
	if _, err := (NotificationChannelSecrets{TelegramBotToken: "123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ12345\r\n"}).NormalizeAndValidate(NotificationChannelTypeTelegram); err == nil {
		t.Fatal("telegram_bot_token with trailing CRLF passed")
	}
	if _, err := (NotificationChannelSecrets{TelegramBotToken: "bad-token"}).NormalizeAndValidate(NotificationChannelTypeTelegram); err == nil {
		t.Fatal("invalid telegram bot token passed")
	}

	// Slack webhook URL allows optional query strings, requires https, forbids fragments/userinfo.
	slackSec, err := (NotificationChannelSecrets{
		SlackWebhookURL:  "https://hooks.slack.com/services/T000/B000/XXXX?source=theia",
		TelegramBotToken: "should-be-stripped",
	}).NormalizeAndValidate(NotificationChannelTypeSlack)
	if err != nil {
		t.Fatalf("Slack NormalizeAndValidate() error = %v", err)
	}
	if slackSec.TelegramBotToken != "" {
		t.Fatalf("expected unrelated secret field stripped, got %+v", slackSec)
	}
	if _, err := (NotificationChannelSecrets{SlackWebhookURL: "http://hooks.slack.com/services/T/B/X"}).NormalizeAndValidate(NotificationChannelTypeSlack); err == nil {
		t.Fatal("Slack http:// URL passed, want https-only error")
	}
	if _, err := (NotificationChannelSecrets{SlackWebhookURL: "https://hooks.slack.com/services/T/B/X#frag"}).NormalizeAndValidate(NotificationChannelTypeSlack); err == nil {
		t.Fatal("Slack URL with fragment passed")
	}
}

func TestAlertRule_Validate_MetricHysteresisAndPresent(t *testing.T) {
	// Valid metric rule with hysteresis.
	rule := AlertRule{
		UID:       "custom-high-cpu",
		Name:      "High CPU",
		Kind:      AlertRuleKindMetric,
		QueryExpr: "theia_device_cpu_utilization_percent",
		Condition: AlertCondition{
			Operator:         AlertConditionOpGT,
			Threshold:        floatPtr(85),
			ResolveThreshold: floatPtr(75),
		},
		Severity: AlertSeverityWarning,
	}
	if err := rule.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if rule.EvalIntervalSeconds != AlertRuleDefaultEvalIntervalSeconds {
		t.Fatalf("EvalIntervalSeconds = %d, want %d", rule.EvalIntervalSeconds, AlertRuleDefaultEvalIntervalSeconds)
	}

	// Valid metric rule with operator == "present".
	presentRule := AlertRule{
		UID:       "custom-present-rule",
		Name:      "Present Metric",
		Kind:      AlertRuleKindMetric,
		QueryExpr: "theia_device_up == 0",
		Condition: AlertCondition{
			Operator: AlertConditionOpPresent,
		},
	}
	if err := presentRule.Validate(); err != nil {
		t.Fatalf("present rule Validate() error = %v", err)
	}

	// Invalid present rule with threshold set.
	badPresent := presentRule
	badPresent.Condition.Threshold = floatPtr(1)
	if err := badPresent.Validate(); err == nil {
		t.Fatal("present rule with threshold passed")
	}

	// Invalid hysteresis (resolve_threshold >= threshold for >).
	badHyst := rule
	badHyst.Condition.ResolveThreshold = floatPtr(85)
	if err := badHyst.Validate(); err == nil {
		t.Fatal("hysteresis resolve_threshold == threshold passed for >")
	}

	// Invalid hysteresis on ==.
	badEqHyst := rule
	badEqHyst.Condition.Operator = AlertConditionOpEQ
	badEqHyst.Condition.ResolveThreshold = floatPtr(0)
	if err := badEqHyst.Validate(); err == nil {
		t.Fatal("hysteresis on == operator passed")
	}

	// Invalid NaN threshold.
	nanRule := rule
	nanRule.Condition.Threshold = floatPtr(math.NaN())
	nanRule.Condition.ResolveThreshold = nil
	if err := nanRule.Validate(); err == nil {
		t.Fatal("NaN threshold passed")
	}
}

func TestAlertRule_Validate_LogAndBuiltinUIDRules(t *testing.T) {
	// Log rule requires monitoring:system:read when log_source_type is theia_backend or all.
	logRule := AlertRule{
		UID:  "custom-backend-errors",
		Name: "Backend Errors",
		Kind: AlertRuleKindLog,
		Condition: AlertCondition{
			Operator:      AlertConditionOpGT,
			Threshold:     floatPtr(5),
			LogSourceType: "theia_backend",
			LogSeverities: []string{"error", "critical"},
			GroupBy:       "severity",
		},
	}
	if err := logRule.Validate(); err == nil {
		t.Fatal("theia_backend log rule without required_permission passed")
	}
	logRule.RequiredPermission = PermissionMonitoringSystemRead
	if err := logRule.Validate(); err != nil {
		t.Fatalf("valid log rule Validate() error = %v", err)
	}
	if logRule.Condition.LogWindowSeconds != AlertRuleDefaultLogWindowSeconds {
		t.Fatalf("LogWindowSeconds = %d, want %d", logRule.Condition.LogWindowSeconds, AlertRuleDefaultLogWindowSeconds)
	}

	// Log rule disallows operator == "present".
	logPresent := logRule
	logPresent.Condition.Operator = AlertConditionOpPresent
	logPresent.Condition.Threshold = nil
	if err := logPresent.Validate(); err == nil {
		t.Fatal("log rule with present operator passed")
	}

	// Built-in vs custom UID rules.
	customWithBuiltinPrefix := AlertRule{
		UID:       "builtin-spoof",
		Name:      "Spoof",
		Kind:      AlertRuleKindMetric,
		QueryExpr: "up",
		Condition: AlertCondition{Operator: AlertConditionOpEQ, Threshold: floatPtr(0)},
	}
	if err := customWithBuiltinPrefix.Validate(); err == nil {
		t.Fatal("custom rule with builtin- prefix passed")
	}

	builtinWithoutPrefix := AlertRule{
		UID:            "device-down",
		Name:           "DeviceDown",
		Kind:           AlertRuleKindMetric,
		QueryExpr:      "theia_device_up",
		Condition:      AlertCondition{Operator: AlertConditionOpEQ, Threshold: floatPtr(0)},
		IsBuiltin:      true,
		BuiltinVersion: 1,
	}
	if err := builtinWithoutPrefix.Validate(); err == nil {
		t.Fatal("built-in rule without builtin- prefix passed")
	}
}

func TestValidateBuiltinRuleUpdate(t *testing.T) {
	existing := AlertRule{
		ID:                    "builtin-alert-high-cpu",
		UID:                   "builtin-alert-high-cpu",
		Name:                  "HighCPU",
		RuleGroup:             "theia_device_alerts",
		Kind:                  AlertRuleKindMetric,
		QueryExpr:             "theia_device_cpu_utilization_percent",
		Condition:             AlertCondition{Operator: AlertConditionOpGT, Threshold: floatPtr(85)},
		EvalIntervalSeconds:   60,
		ForSeconds:            60,
		ResolveForSeconds:     0,
		RepeatIntervalSeconds: 14400,
		Severity:              AlertSeverityWarning,
		NotifyOnResolve:       true,
		Enabled:               true,
		IsBuiltin:             true,
		BuiltinVersion:        1,
		RequiredPermission:    "",
	}

	// Allowed mutable fields update cleanly.
	allowed := existing
	allowed.Enabled = false
	allowed.ChannelIDs = []string{"ch-1"}
	allowed.ForSeconds = 120
	allowed.ResolveForSeconds = 30
	allowed.RepeatIntervalSeconds = 3600
	allowed.Severity = AlertSeverityCritical
	allowed.NotifyOnResolve = false
	allowed.Annotations = map[string]string{"summary": "Custom summary"}
	allowed.Condition.Threshold = floatPtr(90)
	allowed.Condition.ResolveThreshold = floatPtr(80)
	allowed.UpdatedBy = strPtr("user-1")
	if err := ValidateBuiltinRuleUpdate(existing, allowed); err != nil {
		t.Fatalf("ValidateBuiltinRuleUpdate(allowed) error = %v", err)
	}

	// Every immutable field mutation must fail with ErrAlertRuleBuiltinProtected.
	immutableCases := []struct {
		name   string
		mutate func(*AlertRule)
	}{
		{name: "uid", mutate: func(r *AlertRule) { r.UID = "builtin-other" }},
		{name: "name", mutate: func(r *AlertRule) { r.Name = "Renamed" }},
		{name: "description", mutate: func(r *AlertRule) { r.Description = "Modified description" }},
		{name: "rule_group", mutate: func(r *AlertRule) { r.RuleGroup = "other_group" }},
		{name: "kind", mutate: func(r *AlertRule) { r.Kind = AlertRuleKindLog }},
		{name: "query_expr", mutate: func(r *AlertRule) { r.QueryExpr = "up" }},
		{name: "datasource_id", mutate: func(r *AlertRule) { r.DatasourceID = strPtr("ds-2") }},
		{name: "eval_interval_seconds", mutate: func(r *AlertRule) { r.EvalIntervalSeconds = 120 }},
		{name: "labels", mutate: func(r *AlertRule) { r.Labels = map[string]string{"team": "other"} }},
		{name: "required_permission", mutate: func(r *AlertRule) { r.RequiredPermission = PermissionMonitoringSystemRead }},
		{name: "condition.operator", mutate: func(r *AlertRule) { r.Condition.Operator = AlertConditionOpGTE }},
	}
	for _, tc := range immutableCases {
		t.Run(tc.name, func(t *testing.T) {
			mutated := existing
			tc.mutate(&mutated)
			err := ValidateBuiltinRuleUpdate(existing, mutated)
			if !errors.Is(err, ErrAlertRuleBuiltinProtected) {
				t.Fatalf("ValidateBuiltinRuleUpdate(%s) error = %v, want ErrAlertRuleBuiltinProtected", tc.name, err)
			}
		})
	}
}

func TestAlertSilence_ValidateAndLifecycle(t *testing.T) {
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	silence := AlertSilence{
		Comment:  "Planned maintenance window",
		DeviceID: strPtr("dev-1"),
		Matchers: []AlertLabelMatcher{
			{Name: "severity", Operator: AlertMatcherOpRegex, Value: "^(warning|critical)$"},
		},
		StartsAt: now,
		EndsAt:   now.Add(2 * time.Hour),
	}
	if err := silence.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if !silence.IsActive(now.Add(30 * time.Minute)) {
		t.Fatal("IsActive() = false, want true inside window")
	}
	if got := silence.Status(now.Add(-time.Minute)); got != "pending" {
		t.Fatalf("Status(before) = %q, want pending", got)
	}
	if got := silence.Status(now.Add(30 * time.Minute)); got != "active" {
		t.Fatalf("Status(during) = %q, want active", got)
	}
	if got := silence.Status(now.Add(2 * time.Hour)); got != "expired" {
		t.Fatalf("Status(at end) = %q, want expired", got)
	}

	expiredAt := now.Add(15 * time.Minute)
	silence.ExpiredAt = &expiredAt
	if silence.IsActive(now.Add(30 * time.Minute)) {
		t.Fatal("IsActive() = true after ExpiredAt")
	}
	if got := silence.Status(now.Add(30 * time.Minute)); got != "expired" {
		t.Fatalf("Status(after ExpiredAt) = %q, want expired", got)
	}

	// Missing scope fails.
	noScope := AlertSilence{
		Comment:  "No scope",
		StartsAt: now,
		EndsAt:   now.Add(time.Hour),
	}
	if err := noScope.Validate(); err == nil {
		t.Fatal("Validate() = nil, want error for missing scope")
	}

	// Invalid matcher regex fails.
	badRegex := AlertSilence{
		Comment: "Bad regex",
		Matchers: []AlertLabelMatcher{
			{Name: "hostname", Operator: AlertMatcherOpRegex, Value: "[unclosed"},
		},
		StartsAt: now,
		EndsAt:   now.Add(time.Hour),
	}
	if err := badRegex.Validate(); err == nil {
		t.Fatal("Validate() = nil, want error for invalid matcher regex")
	}
}
