package domain

// This file defines the Milestone 6 native alerting domain models, validation rules,
// safe public projections, built-in rule editability guards, and repository contracts.

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// NotificationChannelType identifies the delivery transport for a notification channel.
type NotificationChannelType string

const (
	NotificationChannelTypeWebhook  NotificationChannelType = "webhook"
	NotificationChannelTypeTelegram NotificationChannelType = "telegram"
	NotificationChannelTypeEmail    NotificationChannelType = "email"
	NotificationChannelTypeSlack    NotificationChannelType = "slack"
)

// AlertRuleKind distinguishes PromQL metric rules from LogsQL log rules.
type AlertRuleKind string

const (
	AlertRuleKindMetric AlertRuleKind = "metric"
	AlertRuleKindLog    AlertRuleKind = "log"
)

// AlertSeverity classifies the operational urgency of an alert rule or incident.
type AlertSeverity string

const (
	AlertSeverityCritical AlertSeverity = "critical"
	AlertSeverityWarning  AlertSeverity = "warning"
	AlertSeverityInfo     AlertSeverity = "info"
)

// AlertConditionOperator defines the comparison operator evaluated against a metric or log count.
type AlertConditionOperator string

const (
	AlertConditionOpGT      AlertConditionOperator = ">"
	AlertConditionOpGTE     AlertConditionOperator = ">="
	AlertConditionOpLT      AlertConditionOperator = "<"
	AlertConditionOpLTE     AlertConditionOperator = "<="
	AlertConditionOpEQ      AlertConditionOperator = "=="
	AlertConditionOpNEQ     AlertConditionOperator = "!="
	AlertConditionOpPresent AlertConditionOperator = "present"
)

// AlertInstanceState tracks the lifecycle state of a live alert instance.
type AlertInstanceState string

const (
	AlertInstanceStatePending  AlertInstanceState = "pending"
	AlertInstanceStateFiring   AlertInstanceState = "firing"
	AlertInstanceStateResolved AlertInstanceState = "resolved"
)

// AlertHistoryEventType classifies persisted alert lifecycle and delivery audit events.
type AlertHistoryEventType string

const (
	AlertHistoryEventFiring             AlertHistoryEventType = "firing"
	AlertHistoryEventResolved           AlertHistoryEventType = "resolved"
	AlertHistoryEventSilenced           AlertHistoryEventType = "silenced"
	AlertHistoryEventNotificationSent   AlertHistoryEventType = "notification_sent"
	AlertHistoryEventNotificationFailed AlertHistoryEventType = "notification_failed"
)

// AlertMatcherOperator defines label matching semantics on an alert silence.
type AlertMatcherOperator string

const (
	AlertMatcherOpEQ       AlertMatcherOperator = "="
	AlertMatcherOpNEQ      AlertMatcherOperator = "!="
	AlertMatcherOpRegex    AlertMatcherOperator = "=~"
	AlertMatcherOpNotRegex AlertMatcherOperator = "!~"
)

// Validation bounds and canonical defaults for alerting rules, silences, channels, and history.
const (
	AlertRuleMinEvalIntervalSeconds       = 15
	AlertRuleMaxEvalIntervalSeconds       = 3600
	AlertRuleDefaultEvalIntervalSeconds   = 60
	AlertRuleMaxForSeconds                = 86400
	AlertRuleMaxResolveForSeconds         = 86400
	AlertRuleDefaultRepeatIntervalSeconds = 14400
	AlertRuleMaxRepeatIntervalSeconds     = 604800
	AlertRuleMinLogWindowSeconds          = 15
	AlertRuleMaxLogWindowSeconds          = 86400
	AlertRuleDefaultLogWindowSeconds      = 300

	AlertRuleMaxUIDLength         = 64
	AlertRuleMaxNameLength        = 128
	AlertRuleMaxDescriptionLength = 1024
	AlertRuleMaxGroupLength       = 64
	AlertRuleMaxQueryLength       = 4096
	AlertRuleMaxChannelIDs        = 32
	AlertRuleMaxLabels            = 32
	AlertRuleMaxAnnotations       = 16
	AlertRuleMaxLogPatternLength  = 512
	AlertRuleMaxLogTopics         = 20

	AlertSilenceMaxCommentLength = 512
	AlertSilenceMaxMatchers      = 16
	AlertSilenceMaxDuration      = 365 * 24 * time.Hour

	NotificationChannelMaxNameLength       = 128
	NotificationChannelMaxURLLength        = 2048
	NotificationChannelMaxHeaders          = 16
	NotificationChannelMaxRecipients       = 20
	NotificationChannelMaxSecretLength     = 4096
	NotificationChannelMaxSMTPHostLength   = 255
	NotificationChannelMaxSMTPUserLength   = 256
	NotificationChannelMaxSubjectPrefixLen = 80
	NotificationChannelMaxSlackFieldLength = 80

	AlertHistoryDefaultRetentionDays = 90

	TelegramDefaultAPIBaseURL = "https://api.telegram.org"
	SMTPDefaultPort           = 587
	SMTPTLSModeStartTLS       = "starttls"
	SMTPTLSModeTLS            = "tls"
	SMTPTLSModeNone           = "none"
)

// Sentinel errors returned by MonitoringAlertingRepository implementations and domain guards.
var (
	ErrAlertRuleNotFound           = errors.New("alert rule not found")
	ErrAlertRuleConflict           = errors.New("alert rule with this uid already exists")
	ErrAlertRuleBuiltinProtected   = errors.New("built-in alert rule cannot be deleted or have immutable fields modified")
	ErrAlertSilenceNotFound        = errors.New("alert silence not found")
	ErrAlertReferenceNotFound      = errors.New("referenced monitoring entity not found")
	ErrNotificationChannelNotFound = errors.New("notification channel not found")
	ErrNotificationChannelConflict = errors.New("notification channel with this name already exists")
)

var (
	alertRuleUIDPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	alertLabelKeyPattern     = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,63}$`)
	telegramChatIDPattern    = regexp.MustCompile(`^(-?[0-9]{1,32}|@[A-Za-z0-9_]{5,64})$`)
	telegramBotTokenPattern  = regexp.MustCompile(`^[0-9]{5,20}:[A-Za-z0-9_-]{20,128}$`)
	reservedCustomAlertSlugs = map[string]struct{}{
		"rules":    {},
		"active":   {},
		"history":  {},
		"silences": {},
		"channels": {},
		"test":     {},
	}
	forbiddenWebhookHeaders = map[string]struct{}{
		"authorization":         {},
		"host":                  {},
		"content-type":          {},
		"x-theia-signature-256": {},
		"x-theia-event":         {},
		"user-agent":            {},
	}
)

// NotificationChannel is the internal persisted notification channel model.
// EncryptedSecret is tagged json:"-" so accidental marshaling never exposes ciphertext.
type NotificationChannel struct {
	ID                string                    `json:"id"`
	Name              string                    `json:"name"`
	Type              NotificationChannelType   `json:"type"`
	Enabled           bool                      `json:"enabled"`
	Config            NotificationChannelConfig `json:"config"`
	EncryptedSecret   string                    `json:"-"`
	CreatedBy         *string                   `json:"created_by,omitempty"`
	CreatedByUsername string                    `json:"created_by_username,omitempty"`
	UpdatedBy         *string                   `json:"updated_by,omitempty"`
	UpdatedByUsername string                    `json:"updated_by_username,omitempty"`
	CreatedAt         time.Time                 `json:"created_at"`
	UpdatedAt         time.Time                 `json:"updated_at"`
}

// NotificationChannelConfig holds strictly non-secret channel configuration persisted in config_json.
type NotificationChannelConfig struct {
	// Webhook
	WebhookURL     string            `json:"webhook_url,omitempty"`
	WebhookMethod  string            `json:"webhook_method,omitempty"`
	WebhookHeaders map[string]string `json:"webhook_headers,omitempty"`
	// Telegram
	TelegramChatID     string `json:"telegram_chat_id,omitempty"`
	TelegramThreadID   *int64 `json:"telegram_thread_id,omitempty"`
	TelegramAPIBaseURL string `json:"telegram_api_base_url,omitempty"`
	// Email (SMTP)
	SMTPHost          string   `json:"smtp_host,omitempty"`
	SMTPPort          int      `json:"smtp_port,omitempty"`
	SMTPUsername      string   `json:"smtp_username,omitempty"`
	SMTPFrom          string   `json:"smtp_from,omitempty"`
	SMTPTo            []string `json:"smtp_to,omitempty"`
	SMTPTLSMode       string   `json:"smtp_tls_mode,omitempty"`
	SMTPSubjectPrefix string   `json:"smtp_subject_prefix,omitempty"`
	// Slack (webhook URL lives strictly in NotificationChannelSecrets)
	SlackChannel  string `json:"slack_channel,omitempty"`
	SlackUsername string `json:"slack_username,omitempty"`
	// Shared transport option (webhook / email)
	TLSSkipVerify bool `json:"tls_skip_verify,omitempty"`
}

// NotificationChannelSecrets holds decrypted secret credentials in memory only.
// Serialized as JSON into a single theia:v1: envelope in monitoring_notification_channels.encrypted_secret.
type NotificationChannelSecrets struct {
	WebhookAuthHeader string `json:"webhook_auth_header,omitempty"`
	WebhookSecret     string `json:"webhook_secret,omitempty"`
	TelegramBotToken  string `json:"telegram_bot_token,omitempty"`
	SMTPPassword      string `json:"smtp_password,omitempty"`
	SlackWebhookURL   string `json:"slack_webhook_url,omitempty"`
}

// NotificationChannelPublicView is the safe API projection returned to datasources:manage callers.
type NotificationChannelPublicView struct {
	ID                string                    `json:"id"`
	Name              string                    `json:"name"`
	Type              NotificationChannelType   `json:"type"`
	Enabled           bool                      `json:"enabled"`
	Config            NotificationChannelConfig `json:"config"`
	HasSecret         bool                      `json:"has_secret"`
	CreatedBy         *string                   `json:"created_by,omitempty"`
	CreatedByUsername string                    `json:"created_by_username,omitempty"`
	UpdatedBy         *string                   `json:"updated_by,omitempty"`
	UpdatedByUsername string                    `json:"updated_by_username,omitempty"`
	CreatedAt         time.Time                 `json:"created_at"`
	UpdatedAt         time.Time                 `json:"updated_at"`
}

// NotificationChannelSummaryView is the minimal redacted projection returned to alerts:manage callers
// who do not hold datasources:manage.
type NotificationChannelSummaryView struct {
	ID      string                  `json:"id"`
	Name    string                  `json:"name"`
	Type    NotificationChannelType `json:"type"`
	Enabled bool                    `json:"enabled"`
}

// NotificationChannelWrite carries a channel create/update payload alongside explicit secret mutation intent.
type NotificationChannelWrite struct {
	Channel     NotificationChannel
	Secrets     *NotificationChannelSecrets
	ClearSecret bool
}

// AlertCondition encodes metric threshold/hysteresis or log filter/count evaluation rules in condition_json.
type AlertCondition struct {
	Operator         AlertConditionOperator `json:"operator"`
	Threshold        *float64               `json:"threshold,omitempty"`
	ResolveThreshold *float64               `json:"resolve_threshold,omitempty"`
	LogWindowSeconds int                    `json:"log_window_seconds,omitempty"`
	LogSourceType    string                 `json:"log_source_type,omitempty"`
	LogSeverities    []string               `json:"log_severities,omitempty"`
	LogTopics        []string               `json:"log_topics,omitempty"`
	LogPattern       string                 `json:"log_pattern,omitempty"`
	GroupBy          string                 `json:"group_by,omitempty"`
	LogDeviceID      string                 `json:"log_device_id,omitempty"`
}

// AlertRule represents a persisted built-in or custom metric/log alerting rule.
type AlertRule struct {
	ID                    string            `json:"id"`
	UID                   string            `json:"uid"`
	Name                  string            `json:"name"`
	Description           string            `json:"description"`
	RuleGroup             string            `json:"rule_group"`
	Kind                  AlertRuleKind     `json:"kind"`
	DatasourceID          *string           `json:"datasource_id,omitempty"`
	QueryExpr             string            `json:"query_expr"`
	Condition             AlertCondition    `json:"condition"`
	EvalIntervalSeconds   int               `json:"eval_interval_seconds"`
	ForSeconds            int               `json:"for_seconds"`
	ResolveForSeconds     int               `json:"resolve_for_seconds"`
	RepeatIntervalSeconds int               `json:"repeat_interval_seconds"`
	Severity              AlertSeverity     `json:"severity"`
	Labels                map[string]string `json:"labels"`
	Annotations           map[string]string `json:"annotations"`
	ChannelIDs            []string          `json:"channel_ids"`
	NotifyOnResolve       bool              `json:"notify_on_resolve"`
	Enabled               bool              `json:"enabled"`
	IsBuiltin             bool              `json:"is_builtin"`
	BuiltinVersion        int               `json:"builtin_version"`
	RequiredPermission    string            `json:"required_permission,omitempty"`
	LastEvalAt            *time.Time        `json:"last_eval_at,omitempty"`
	LastEvalError         string            `json:"last_eval_error,omitempty"`
	CreatedBy             *string           `json:"created_by,omitempty"`
	CreatedByUsername     string            `json:"created_by_username,omitempty"`
	UpdatedBy             *string           `json:"updated_by,omitempty"`
	UpdatedByUsername     string            `json:"updated_by_username,omitempty"`
	CreatedAt             time.Time         `json:"created_at"`
	UpdatedAt             time.Time         `json:"updated_at"`
}

// AlertLabelMatcher defines a single label match predicate on an AlertSilence.
type AlertLabelMatcher struct {
	Name     string               `json:"name"`
	Operator AlertMatcherOperator `json:"operator"`
	Value    string               `json:"value"`
}

// AlertSilence suppresses alert notifications for matching rule, device, area, or label scopes.
type AlertSilence struct {
	ID                string              `json:"id"`
	Comment           string              `json:"comment"`
	RuleID            *string             `json:"rule_id,omitempty"`
	RuleName          string              `json:"rule_name,omitempty"`
	DeviceID          *string             `json:"device_id,omitempty"`
	DeviceHostname    string              `json:"device_hostname,omitempty"`
	AreaID            *string             `json:"area_id,omitempty"`
	AreaName          string              `json:"area_name,omitempty"`
	Matchers          []AlertLabelMatcher `json:"matchers"`
	StartsAt          time.Time           `json:"starts_at"`
	EndsAt            time.Time           `json:"ends_at"`
	ExpiredAt         *time.Time          `json:"expired_at,omitempty"`
	Active            bool                `json:"active"`
	CreatedBy         *string             `json:"created_by,omitempty"`
	CreatedByUsername string              `json:"created_by_username,omitempty"`
	CreatedAt         time.Time           `json:"created_at"`
	UpdatedAt         time.Time           `json:"updated_at"`
}

// AlertInstance represents a live or recently resolved alert incident for a (rule_id, fingerprint) pair.
type AlertInstance struct {
	ID             string             `json:"id"`
	RuleID         string             `json:"rule_id"`
	RuleUID        string             `json:"rule_uid"`
	RuleName       string             `json:"rule_name"`
	RuleGroup      string             `json:"rule_group"`
	Kind           AlertRuleKind      `json:"kind"`
	IsBuiltin      bool               `json:"is_builtin"`
	Fingerprint    string             `json:"fingerprint"`
	State          AlertInstanceState `json:"state"`
	Severity       AlertSeverity      `json:"severity"`
	DeviceID       *string            `json:"device_id,omitempty"`
	Hostname       string             `json:"hostname,omitempty"`
	Labels         map[string]string  `json:"labels"`
	Annotations    map[string]string  `json:"annotations"`
	Summary        string             `json:"summary"`
	Description    string             `json:"description,omitempty"`
	Value          *float64           `json:"value,omitempty"`
	PendingSince   *time.Time         `json:"pending_since,omitempty"`
	FiringSince    *time.Time         `json:"firing_since,omitempty"`
	ResolvedAt     *time.Time         `json:"resolved_at,omitempty"`
	LastEvalAt     time.Time          `json:"last_eval_at"`
	Silenced       bool               `json:"silenced"`
	SilenceIDs     []string           `json:"silence_ids"`
	LastNotifiedAt *time.Time         `json:"last_notified_at,omitempty"`
	UpdatedAt      time.Time          `json:"updated_at"`
}

// AlertHistoryEvent records an immutable alert transition or notification delivery outcome.
type AlertHistoryEvent struct {
	ID                 string                `json:"id"`
	RuleID             *string               `json:"rule_id,omitempty"`
	RuleUID            string                `json:"rule_uid"`
	RuleName           string                `json:"rule_name"`
	RequiredPermission string                `json:"-"`
	Fingerprint        string                `json:"fingerprint"`
	EventType     AlertHistoryEventType `json:"event_type"`
	PreviousState string                `json:"previous_state"`
	State         string                `json:"state"`
	Severity      AlertSeverity         `json:"severity"`
	DeviceID      *string               `json:"device_id,omitempty"`
	Hostname      string                `json:"hostname,omitempty"`
	Summary       string                `json:"summary"`
	Value         *float64              `json:"value,omitempty"`
	Labels        map[string]string     `json:"labels"`
	Details       map[string]any        `json:"details"`
	CreatedAt     time.Time             `json:"created_at"`
}

// AlertRuleListFilter filters rules returned by MonitoringAlertRuleRepository.ListAlertRules.
type AlertRuleListFilter struct {
	Kind         AlertRuleKind
	Group        string
	Enabled      *bool
	IsBuiltin    *bool
	Search       string
	AllowedPerms map[string]bool // nil = unfiltered internal evaluator
}

// AlertSilenceListFilter filters silences returned by MonitoringAlertSilenceRepository.ListAlertSilences.
type AlertSilenceListFilter struct {
	ActiveOnly     bool
	IncludeExpired bool
	RuleID         string
	DeviceID       string
	AreaID         string
}

// AlertInstanceListFilter filters live instances returned by MonitoringAlertInstanceRepository.ListAlertInstances.
type AlertInstanceListFilter struct {
	States       []AlertInstanceState
	Severity     AlertSeverity
	RuleID       string
	DeviceID     string
	Silenced     *bool
	Search       string
	AllowedPerms map[string]bool // nil = unfiltered internal evaluator
}

// AlertHistoryListFilter filters history events returned by MonitoringAlertHistoryRepository.ListAlertHistory.
type AlertHistoryListFilter struct {
	RuleID       string
	DeviceID     string
	EventType    AlertHistoryEventType
	Severity     AlertSeverity
	Since        *time.Time
	Until        *time.Time
	Search       string
	Limit        int
	Offset       int
	AllowedPerms map[string]bool // nil = unfiltered internal caller
}

// AlertHistoryPage holds a paginated slice of AlertHistoryEvent items and total matching count.
type AlertHistoryPage struct {
	Items  []AlertHistoryEvent `json:"items"`
	Total  int                 `json:"total"`
	Limit  int                 `json:"limit"`
	Offset int                 `json:"offset"`
}

// MonitoringNotificationChannelRepository persists notification channels and decrypts channel secrets.
type MonitoringNotificationChannelRepository interface {
	ListNotificationChannels(ctx context.Context) ([]NotificationChannel, error)
	GetNotificationChannelByID(ctx context.Context, id string) (*NotificationChannel, error)
	GetNotificationChannelsByIDs(ctx context.Context, ids []string) ([]NotificationChannel, error)
	CreateNotificationChannel(ctx context.Context, input NotificationChannelWrite) (*NotificationChannel, error)
	UpdateNotificationChannel(ctx context.Context, id string, input NotificationChannelWrite) (*NotificationChannel, error)
	DeleteNotificationChannel(ctx context.Context, id string) error
	DecryptNotificationChannelSecrets(ctx context.Context, ch *NotificationChannel) (NotificationChannelSecrets, error)
}

// MonitoringAlertRuleRepository persists built-in and custom alert rules.
type MonitoringAlertRuleRepository interface {
	ListAlertRules(ctx context.Context, filter AlertRuleListFilter) ([]AlertRule, error)
	GetAlertRuleByID(ctx context.Context, id string) (*AlertRule, error)
	GetAlertRuleByUID(ctx context.Context, uid string) (*AlertRule, error)
	CreateAlertRule(ctx context.Context, rule *AlertRule) (*AlertRule, error)
	UpdateAlertRule(ctx context.Context, id string, rule *AlertRule) (*AlertRule, error)
	SetAlertRuleEnabled(ctx context.Context, id string, enabled bool, updatedBy *string) (*AlertRule, error)
	UpdateAlertRuleEvalStatus(ctx context.Context, ruleID string, evaluatedAt time.Time, evalErr string) error
	DeleteAlertRule(ctx context.Context, id string) error
	SyncBuiltinAlertRules(ctx context.Context, builtins []AlertRule) error
}

// MonitoringAlertSilenceRepository persists alert silences.
type MonitoringAlertSilenceRepository interface {
	ListAlertSilences(ctx context.Context, filter AlertSilenceListFilter) ([]AlertSilence, error)
	ListActiveAlertSilences(ctx context.Context, at time.Time) ([]AlertSilence, error)
	GetAlertSilenceByID(ctx context.Context, id string) (*AlertSilence, error)
	CreateAlertSilence(ctx context.Context, silence *AlertSilence) (*AlertSilence, error)
	ExpireAlertSilence(ctx context.Context, id string, expiredAt time.Time) (*AlertSilence, error)
	DeleteAlertSilence(ctx context.Context, id string) error
}

// MonitoringAlertInstanceRepository persists active and recently resolved alert instances.
type MonitoringAlertInstanceRepository interface {
	ListAlertInstances(ctx context.Context, filter AlertInstanceListFilter) ([]AlertInstance, error)
	ListAlertInstancesByRule(ctx context.Context, ruleID string) ([]AlertInstance, error)
	UpsertAlertInstance(ctx context.Context, instance *AlertInstance) (*AlertInstance, error)
	DeleteAlertInstance(ctx context.Context, ruleID, fingerprint string) error
	MarkAlertInstanceNotified(ctx context.Context, ruleID, fingerprint string, notifiedAt time.Time) error
	DeleteStaleResolvedAlertInstances(ctx context.Context, cutoff time.Time) (int64, error)
}

// MonitoringAlertHistoryRepository persists alert lifecycle and delivery history.
type MonitoringAlertHistoryRepository interface {
	AppendAlertHistory(ctx context.Context, event *AlertHistoryEvent) error
	ListAlertHistory(ctx context.Context, filter AlertHistoryListFilter) (*AlertHistoryPage, error)
	PruneAlertHistory(ctx context.Context, cutoff time.Time) (int64, error)
}

// MonitoringAlertingRepository composes all five alerting repository interfaces.
type MonitoringAlertingRepository interface {
	MonitoringNotificationChannelRepository
	MonitoringAlertRuleRepository
	MonitoringAlertSilenceRepository
	MonitoringAlertInstanceRepository
	MonitoringAlertHistoryRepository
}

// Clone returns a deep copy of NotificationChannelConfig so callers cannot mutate shared maps/slices.
func (c NotificationChannelConfig) Clone() NotificationChannelConfig {
	cloned := c
	if c.WebhookHeaders != nil {
		cloned.WebhookHeaders = make(map[string]string, len(c.WebhookHeaders))
		for k, v := range c.WebhookHeaders {
			cloned.WebhookHeaders[k] = v
		}
	}
	if c.TelegramThreadID != nil {
		v := *c.TelegramThreadID
		cloned.TelegramThreadID = &v
	}
	if c.SMTPTo != nil {
		cloned.SMTPTo = make([]string, len(c.SMTPTo))
		copy(cloned.SMTPTo, c.SMTPTo)
	}
	return cloned
}

// PublicView returns a safe API projection with no secret material exposed.
func (c NotificationChannel) PublicView() NotificationChannelPublicView {
	var createdBy, updatedBy *string
	if c.CreatedBy != nil {
		v := *c.CreatedBy
		createdBy = &v
	}
	if c.UpdatedBy != nil {
		v := *c.UpdatedBy
		updatedBy = &v
	}
	return NotificationChannelPublicView{
		ID:                c.ID,
		Name:              c.Name,
		Type:              c.Type,
		Enabled:           c.Enabled,
		Config:            c.Config.Clone(),
		HasSecret:         strings.TrimSpace(c.EncryptedSecret) != "",
		CreatedBy:         createdBy,
		CreatedByUsername: c.CreatedByUsername,
		UpdatedBy:         updatedBy,
		UpdatedByUsername: c.UpdatedByUsername,
		CreatedAt:         c.CreatedAt,
		UpdatedAt:         c.UpdatedAt,
	}
}

// SummaryView returns the minimal redacted projection for alerts:manage callers without datasources:manage.
func (c NotificationChannel) SummaryView() NotificationChannelSummaryView {
	return NotificationChannelSummaryView{
		ID:      c.ID,
		Name:    c.Name,
		Type:    c.Type,
		Enabled: c.Enabled,
	}
}

// IsEmpty reports whether no secret fields are populated.
func (s NotificationChannelSecrets) IsEmpty() bool {
	return s.WebhookAuthHeader == "" &&
		s.WebhookSecret == "" &&
		s.TelegramBotToken == "" &&
		s.SMTPPassword == "" &&
		s.SlackWebhookURL == ""
}

// Clone returns a copy of NotificationChannelSecrets.
func (s NotificationChannelSecrets) Clone() NotificationChannelSecrets {
	return s
}

// NormalizeAndValidate validates only the secret fields matching chType and strips unrelated fields.
func (s NotificationChannelSecrets) NormalizeAndValidate(chType NotificationChannelType) (NotificationChannelSecrets, error) {
	normalizedType := NotificationChannelType(strings.ToLower(strings.TrimSpace(string(chType))))
	switch normalizedType {
	case NotificationChannelTypeWebhook:
		if containsDisallowedHeaderValueChars(s.WebhookAuthHeader) {
			return NotificationChannelSecrets{}, errors.New("webhook_auth_header contains disallowed control characters")
		}
		authHeader := strings.TrimSpace(s.WebhookAuthHeader)
		if authHeader != "" {
			if len(authHeader) > NotificationChannelMaxSecretLength {
				return NotificationChannelSecrets{}, fmt.Errorf("webhook_auth_header exceeds maximum length of %d bytes", NotificationChannelMaxSecretLength)
			}
		}
		webhookSecret := s.WebhookSecret
		if webhookSecret != "" {
			if len(webhookSecret) > NotificationChannelMaxSecretLength {
				return NotificationChannelSecrets{}, fmt.Errorf("webhook_secret exceeds maximum length of %d bytes", NotificationChannelMaxSecretLength)
			}
			if containsDisallowedControlChars(webhookSecret) {
				return NotificationChannelSecrets{}, errors.New("webhook_secret contains disallowed control characters")
			}
		}
		return NotificationChannelSecrets{
			WebhookAuthHeader: authHeader,
			WebhookSecret:     webhookSecret,
		}, nil

	case NotificationChannelTypeTelegram:
		if containsDisallowedControlChars(s.TelegramBotToken) {
			return NotificationChannelSecrets{}, errors.New("telegram_bot_token contains disallowed control characters")
		}
		token := strings.TrimSpace(s.TelegramBotToken)
		if token == "" {
			return NotificationChannelSecrets{}, errors.New("telegram_bot_token is required for telegram channels")
		}
		if !telegramBotTokenPattern.MatchString(token) {
			return NotificationChannelSecrets{}, errors.New("telegram_bot_token format is invalid")
		}
		return NotificationChannelSecrets{TelegramBotToken: token}, nil

	case NotificationChannelTypeEmail:
		pw := s.SMTPPassword
		if pw != "" {
			if len(pw) > NotificationChannelMaxSecretLength {
				return NotificationChannelSecrets{}, fmt.Errorf("smtp_password exceeds maximum length of %d bytes", NotificationChannelMaxSecretLength)
			}
			if containsDisallowedControlChars(pw) {
				return NotificationChannelSecrets{}, errors.New("smtp_password contains disallowed control characters")
			}
		}
		return NotificationChannelSecrets{SMTPPassword: pw}, nil

	case NotificationChannelTypeSlack:
		if containsDisallowedControlChars(s.SlackWebhookURL) {
			return NotificationChannelSecrets{}, errors.New("slack_webhook_url contains disallowed control characters")
		}
		rawURL := strings.TrimSpace(s.SlackWebhookURL)
		if rawURL == "" {
			return NotificationChannelSecrets{}, errors.New("slack_webhook_url is required for slack channels")
		}
		if err := validateChannelURLSyntax("slack_webhook_url", rawURL, true, true); err != nil {
			return NotificationChannelSecrets{}, err
		}
		return NotificationChannelSecrets{SlackWebhookURL: rawURL}, nil

	default:
		return NotificationChannelSecrets{}, fmt.Errorf("unsupported notification channel type %q", chType)
	}
}

// ValidateWithConfig checks cross-field invariants between secrets and channel config
// (such as forbidding SMTP password when smtp_tls_mode is none).
func (s NotificationChannelSecrets) ValidateWithConfig(chType NotificationChannelType, cfg NotificationChannelConfig) error {
	normalizedType := NotificationChannelType(strings.ToLower(strings.TrimSpace(string(chType))))
	if normalizedType == NotificationChannelTypeEmail {
		tlsMode := strings.ToLower(strings.TrimSpace(cfg.SMTPTLSMode))
		if tlsMode == SMTPTLSModeNone && s.SMTPPassword != "" {
			return errors.New("smtp_password is not allowed when smtp_tls_mode is none")
		}
	}
	return nil
}

// Validate normalizes and validates a NotificationChannel, stripping config fields belonging to other types.
func (c *NotificationChannel) Validate() error {
	if c == nil {
		return errors.New("notification channel is required")
	}

	c.ID = strings.TrimSpace(c.ID)
	c.Name = strings.TrimSpace(c.Name)
	c.Type = NotificationChannelType(strings.ToLower(strings.TrimSpace(string(c.Type))))

	if c.Name == "" {
		return errors.New("notification channel name is required")
	}
	if utf8.RuneCountInString(c.Name) > NotificationChannelMaxNameLength {
		return fmt.Errorf("notification channel name exceeds maximum length of %d characters", NotificationChannelMaxNameLength)
	}
	if containsDisallowedControlChars(c.Name) {
		return errors.New("notification channel name contains disallowed control characters")
	}

	switch c.Type {
	case NotificationChannelTypeWebhook:
		if containsDisallowedControlChars(c.Config.WebhookURL) {
			return errors.New("webhook_url contains disallowed control characters")
		}
		rawURL := strings.TrimSpace(c.Config.WebhookURL)
		if rawURL == "" {
			return errors.New("webhook_url is required for webhook channels")
		}
		if err := validateChannelURLSyntax("webhook_url", rawURL, false, true); err != nil {
			return err
		}
		method := strings.ToUpper(strings.TrimSpace(c.Config.WebhookMethod))
		if method == "" {
			method = "POST"
		}
		if method != "POST" && method != "PUT" {
			return fmt.Errorf("unsupported webhook_method %q: must be POST or PUT", method)
		}
		var normalizedHeaders map[string]string
		if len(c.Config.WebhookHeaders) > 0 {
			if len(c.Config.WebhookHeaders) > NotificationChannelMaxHeaders {
				return fmt.Errorf("webhook_headers exceeds maximum of %d headers", NotificationChannelMaxHeaders)
			}
			normalizedHeaders = make(map[string]string, len(c.Config.WebhookHeaders))
			seenLower := make(map[string]struct{}, len(c.Config.WebhookHeaders))
			for rawName, val := range c.Config.WebhookHeaders {
				if containsDisallowedControlChars(rawName) {
					return fmt.Errorf("webhook header %q contains disallowed control characters", strings.TrimSpace(rawName))
				}
				name := strings.TrimSpace(rawName)
				if err := validateWebhookCustomHeaderName(name); err != nil {
					return err
				}
				lower := strings.ToLower(name)
				if _, exists := seenLower[lower]; exists {
					return fmt.Errorf("duplicate webhook header %q", name)
				}
				seenLower[lower] = struct{}{}
				if val == "" {
					return fmt.Errorf("webhook header %q value cannot be empty", name)
				}
				if len(val) > DatasourceMaxHeaderValueLength {
					return fmt.Errorf("webhook header %q value exceeds maximum length of %d bytes", name, DatasourceMaxHeaderValueLength)
				}
				if containsDisallowedHeaderValueChars(val) {
					return fmt.Errorf("webhook header %q value contains disallowed control characters", name)
				}
				normalizedHeaders[name] = val
			}
		}
		c.Config = NotificationChannelConfig{
			WebhookURL:     rawURL,
			WebhookMethod:  method,
			WebhookHeaders: normalizedHeaders,
			TLSSkipVerify:  c.Config.TLSSkipVerify,
		}

	case NotificationChannelTypeTelegram:
		if containsDisallowedControlChars(c.Config.TelegramChatID) {
			return errors.New("telegram_chat_id contains disallowed control characters")
		}
		chatID := strings.TrimSpace(c.Config.TelegramChatID)
		if chatID == "" {
			return errors.New("telegram_chat_id is required for telegram channels")
		}
		if !telegramChatIDPattern.MatchString(chatID) {
			return errors.New("telegram_chat_id must be a numeric chat ID or @channel username")
		}
		var threadID *int64
		if c.Config.TelegramThreadID != nil {
			if *c.Config.TelegramThreadID <= 0 {
				return errors.New("telegram_thread_id must be positive")
			}
			v := *c.Config.TelegramThreadID
			threadID = &v
		}
		if containsDisallowedControlChars(c.Config.TelegramAPIBaseURL) {
			return errors.New("telegram_api_base_url contains disallowed control characters")
		}
		apiBase := strings.TrimRight(strings.TrimSpace(c.Config.TelegramAPIBaseURL), "/")
		if apiBase != "" {
			if err := validateChannelURLSyntax("telegram_api_base_url", apiBase, false, false); err != nil {
				return err
			}
		}
		c.Config = NotificationChannelConfig{
			TelegramChatID:     chatID,
			TelegramThreadID:   threadID,
			TelegramAPIBaseURL: apiBase,
		}

	case NotificationChannelTypeEmail:
		if containsDisallowedControlChars(c.Config.SMTPHost) {
			return errors.New("smtp_host contains invalid characters")
		}
		host := strings.TrimSpace(c.Config.SMTPHost)
		if host == "" {
			return errors.New("smtp_host is required for email channels")
		}
		if len(host) > NotificationChannelMaxSMTPHostLength {
			return fmt.Errorf("smtp_host exceeds maximum length of %d bytes", NotificationChannelMaxSMTPHostLength)
		}
		if strings.ContainsAny(host, " \t/:\\@") {
			return errors.New("smtp_host contains invalid characters")
		}
		port := c.Config.SMTPPort
		if port == 0 {
			port = SMTPDefaultPort
		}
		if port < 1 || port > 65535 {
			return errors.New("smtp_port must be between 1 and 65535")
		}
		tlsMode := strings.ToLower(strings.TrimSpace(c.Config.SMTPTLSMode))
		if tlsMode == "" {
			tlsMode = SMTPTLSModeStartTLS
		}
		switch tlsMode {
		case SMTPTLSModeStartTLS, SMTPTLSModeTLS, SMTPTLSModeNone:
		default:
			return fmt.Errorf("unsupported smtp_tls_mode %q: must be starttls, tls, or none", tlsMode)
		}
		if containsDisallowedControlChars(c.Config.SMTPUsername) {
			return errors.New("smtp_username contains disallowed control characters")
		}
		username := strings.TrimSpace(c.Config.SMTPUsername)
		if len(username) > NotificationChannelMaxSMTPUserLength {
			return fmt.Errorf("smtp_username exceeds maximum length of %d bytes", NotificationChannelMaxSMTPUserLength)
		}
		if tlsMode == SMTPTLSModeNone && username != "" {
			return errors.New("smtp_username is not allowed when smtp_tls_mode is none")
		}
		if containsDisallowedControlChars(c.Config.SMTPFrom) {
			return errors.New("smtp_from contains disallowed control characters")
		}
		from := strings.TrimSpace(c.Config.SMTPFrom)
		if from == "" {
			return errors.New("smtp_from is required for email channels")
		}
		if err := validateEmailAddress("smtp_from", from); err != nil {
			return err
		}
		if len(c.Config.SMTPTo) == 0 {
			return errors.New("smtp_to requires at least one recipient")
		}
		if len(c.Config.SMTPTo) > NotificationChannelMaxRecipients {
			return fmt.Errorf("smtp_to exceeds maximum of %d recipients", NotificationChannelMaxRecipients)
		}
		seenTo := make(map[string]struct{}, len(c.Config.SMTPTo))
		recipients := make([]string, 0, len(c.Config.SMTPTo))
		for _, rawTo := range c.Config.SMTPTo {
			if containsDisallowedControlChars(rawTo) {
				return errors.New("smtp_to contains disallowed control characters")
			}
			addr := strings.TrimSpace(rawTo)
			if err := validateEmailAddress("smtp_to", addr); err != nil {
				return err
			}
			lower := strings.ToLower(addr)
			if _, dup := seenTo[lower]; dup {
				continue
			}
			seenTo[lower] = struct{}{}
			recipients = append(recipients, addr)
		}
		if len(recipients) == 0 {
			return errors.New("smtp_to requires at least one recipient")
		}
		if containsDisallowedControlChars(c.Config.SMTPSubjectPrefix) {
			return errors.New("smtp_subject_prefix contains disallowed control characters")
		}
		subjectPrefix := strings.TrimSpace(c.Config.SMTPSubjectPrefix)
		if utf8.RuneCountInString(subjectPrefix) > NotificationChannelMaxSubjectPrefixLen {
			return fmt.Errorf("smtp_subject_prefix exceeds maximum length of %d characters", NotificationChannelMaxSubjectPrefixLen)
		}
		c.Config = NotificationChannelConfig{
			SMTPHost:          host,
			SMTPPort:          port,
			SMTPUsername:      username,
			SMTPFrom:          from,
			SMTPTo:            recipients,
			SMTPTLSMode:       tlsMode,
			SMTPSubjectPrefix: subjectPrefix,
			TLSSkipVerify:     c.Config.TLSSkipVerify,
		}

	case NotificationChannelTypeSlack:
		if containsDisallowedControlChars(c.Config.SlackChannel) {
			return errors.New("slack_channel contains disallowed control characters")
		}
		slackChannel := strings.TrimSpace(c.Config.SlackChannel)
		if utf8.RuneCountInString(slackChannel) > NotificationChannelMaxSlackFieldLength {
			return fmt.Errorf("slack_channel exceeds maximum length of %d characters", NotificationChannelMaxSlackFieldLength)
		}
		if containsDisallowedControlChars(c.Config.SlackUsername) {
			return errors.New("slack_username contains disallowed control characters")
		}
		slackUsername := strings.TrimSpace(c.Config.SlackUsername)
		if utf8.RuneCountInString(slackUsername) > NotificationChannelMaxSlackFieldLength {
			return fmt.Errorf("slack_username exceeds maximum length of %d characters", NotificationChannelMaxSlackFieldLength)
		}
		c.Config = NotificationChannelConfig{
			SlackChannel:  slackChannel,
			SlackUsername: slackUsername,
		}

	default:
		return fmt.Errorf("unsupported notification channel type %q", c.Type)
	}

	return nil
}

// Validate normalizes and validates an AlertRule against schema, hysteresis, log, and RBAC invariants.
func (r *AlertRule) Validate() error {
	if r == nil {
		return errors.New("alert rule is required")
	}

	r.ID = strings.TrimSpace(r.ID)
	r.UID = strings.ToLower(strings.TrimSpace(r.UID))
	r.Name = strings.TrimSpace(r.Name)
	r.Description = strings.TrimSpace(r.Description)
	r.RuleGroup = strings.TrimSpace(r.RuleGroup)
	if r.RuleGroup == "" {
		r.RuleGroup = "custom"
	}
	r.Kind = AlertRuleKind(strings.ToLower(strings.TrimSpace(string(r.Kind))))
	r.QueryExpr = strings.TrimSpace(r.QueryExpr)
	r.Severity = AlertSeverity(strings.ToLower(strings.TrimSpace(string(r.Severity))))
	if r.Severity == "" {
		r.Severity = AlertSeverityWarning
	}
	r.RequiredPermission = strings.TrimSpace(r.RequiredPermission)

	if r.DatasourceID != nil {
		trimmed := strings.TrimSpace(*r.DatasourceID)
		if trimmed == "" {
			r.DatasourceID = nil
		} else {
			r.DatasourceID = &trimmed
		}
	}

	if r.IsBuiltin {
		if r.UID == "" {
			return errors.New("built-in alert rule uid is required")
		}
		if len(r.UID) > AlertRuleMaxUIDLength || !alertRuleUIDPattern.MatchString(r.UID) {
			return fmt.Errorf("invalid alert rule uid %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", r.UID)
		}
		if !strings.HasPrefix(r.UID, "builtin-") {
			return fmt.Errorf("built-in alert rule uid %q must start with builtin-", r.UID)
		}
		if r.BuiltinVersion < 1 {
			return errors.New("built-in alert rule builtin_version must be >= 1")
		}
	} else {
		if r.UID != "" {
			if len(r.UID) > AlertRuleMaxUIDLength || !alertRuleUIDPattern.MatchString(r.UID) {
				return fmt.Errorf("invalid alert rule uid %q: must match ^[a-z0-9][a-z0-9_-]{0,63}$", r.UID)
			}
			if strings.HasPrefix(r.UID, "builtin-") {
				return fmt.Errorf("alert rule uid %q uses reserved builtin- prefix", r.UID)
			}
			if _, reserved := reservedCustomAlertSlugs[r.UID]; reserved {
				return fmt.Errorf("alert rule uid %q is reserved", r.UID)
			}
		}
		if r.BuiltinVersion != 0 {
			return errors.New("non-built-in alert rule builtin_version must be 0")
		}
	}

	if r.Name == "" {
		return errors.New("alert rule name is required")
	}
	if utf8.RuneCountInString(r.Name) > AlertRuleMaxNameLength {
		return fmt.Errorf("alert rule name exceeds maximum length of %d characters", AlertRuleMaxNameLength)
	}
	if containsDisallowedControlChars(r.Name) {
		return errors.New("alert rule name contains disallowed control characters")
	}

	if utf8.RuneCountInString(r.Description) > AlertRuleMaxDescriptionLength {
		return fmt.Errorf("alert rule description exceeds maximum length of %d characters", AlertRuleMaxDescriptionLength)
	}
	if strings.ContainsRune(r.Description, '\x00') {
		return errors.New("alert rule description contains NUL byte")
	}

	if utf8.RuneCountInString(r.RuleGroup) > AlertRuleMaxGroupLength {
		return fmt.Errorf("alert rule group exceeds maximum length of %d characters", AlertRuleMaxGroupLength)
	}
	if containsDisallowedControlChars(r.RuleGroup) {
		return errors.New("alert rule group contains disallowed control characters")
	}

	if r.EvalIntervalSeconds == 0 {
		r.EvalIntervalSeconds = AlertRuleDefaultEvalIntervalSeconds
	}
	if r.EvalIntervalSeconds < AlertRuleMinEvalIntervalSeconds || r.EvalIntervalSeconds > AlertRuleMaxEvalIntervalSeconds {
		return fmt.Errorf("eval_interval_seconds must be between %d and %d", AlertRuleMinEvalIntervalSeconds, AlertRuleMaxEvalIntervalSeconds)
	}
	if r.ForSeconds < 0 || r.ForSeconds > AlertRuleMaxForSeconds {
		return fmt.Errorf("for_seconds must be between 0 and %d", AlertRuleMaxForSeconds)
	}
	if r.ResolveForSeconds < 0 || r.ResolveForSeconds > AlertRuleMaxResolveForSeconds {
		return fmt.Errorf("resolve_for_seconds must be between 0 and %d", AlertRuleMaxResolveForSeconds)
	}
	if r.RepeatIntervalSeconds < 0 || r.RepeatIntervalSeconds > AlertRuleMaxRepeatIntervalSeconds {
		return fmt.Errorf("repeat_interval_seconds must be between 0 and %d", AlertRuleMaxRepeatIntervalSeconds)
	}

	switch r.Severity {
	case AlertSeverityCritical, AlertSeverityWarning, AlertSeverityInfo:
	default:
		return fmt.Errorf("unsupported alert severity %q", r.Severity)
	}

	if r.RequiredPermission != "" && !isValidSystemPermission(r.RequiredPermission) {
		return fmt.Errorf("unsupported required_permission %q", r.RequiredPermission)
	}

	if len(r.QueryExpr) > AlertRuleMaxQueryLength {
		return fmt.Errorf("query_expr exceeds maximum length of %d bytes", AlertRuleMaxQueryLength)
	}
	if strings.ContainsRune(r.QueryExpr, '\x00') {
		return errors.New("query_expr contains NUL byte")
	}

	if err := validateAlertRuleCondition(r); err != nil {
		return err
	}

	if err := validateAlertStringMap("labels", r.Labels, AlertRuleMaxLabels); err != nil {
		return err
	}
	if r.Labels == nil {
		r.Labels = map[string]string{}
	}
	if err := validateAlertStringMap("annotations", r.Annotations, AlertRuleMaxAnnotations); err != nil {
		return err
	}
	if r.Annotations == nil {
		r.Annotations = map[string]string{}
	}

	normalizedChannels := make([]string, 0, len(r.ChannelIDs))
	seenChannels := make(map[string]struct{}, len(r.ChannelIDs))
	for _, rawID := range r.ChannelIDs {
		id := strings.TrimSpace(rawID)
		if id == "" {
			return errors.New("channel_ids cannot contain empty entries")
		}
		if containsDisallowedControlChars(id) {
			return errors.New("channel_ids contains disallowed control characters")
		}
		if _, dup := seenChannels[id]; dup {
			continue
		}
		seenChannels[id] = struct{}{}
		normalizedChannels = append(normalizedChannels, id)
	}
	if len(normalizedChannels) > AlertRuleMaxChannelIDs {
		return fmt.Errorf("channel_ids exceeds maximum of %d channels", AlertRuleMaxChannelIDs)
	}
	r.ChannelIDs = normalizedChannels

	return nil
}

// ValidateBuiltinRuleUpdate enforces built-in alert rule editability boundaries.
// Built-in rules allow tuning enabled, channel_ids, for_seconds, resolve_for_seconds,
// repeat_interval_seconds, severity, notify_on_resolve, annotations, condition.threshold,
// condition.resolve_threshold, and updated_by while rejecting mutations to immutable
// identity, query, datasource, permission, and operator fields.
func ValidateBuiltinRuleUpdate(existing, updated AlertRule) error {
	if !existing.IsBuiltin {
		return nil
	}
	if strings.ToLower(strings.TrimSpace(updated.UID)) != strings.ToLower(strings.TrimSpace(existing.UID)) {
		return fmt.Errorf("%w: uid cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if strings.TrimSpace(updated.Name) != strings.TrimSpace(existing.Name) {
		return fmt.Errorf("%w: name cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if strings.TrimSpace(updated.Description) != strings.TrimSpace(existing.Description) {
		return fmt.Errorf("%w: description cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if strings.TrimSpace(updated.RuleGroup) != strings.TrimSpace(existing.RuleGroup) {
		return fmt.Errorf("%w: rule_group cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if AlertRuleKind(strings.ToLower(strings.TrimSpace(string(updated.Kind)))) != existing.Kind {
		return fmt.Errorf("%w: kind cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if strings.TrimSpace(updated.QueryExpr) != strings.TrimSpace(existing.QueryExpr) {
		return fmt.Errorf("%w: query_expr cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if !equalOptionalStringPtrs(existing.DatasourceID, updated.DatasourceID) {
		return fmt.Errorf("%w: datasource_id cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if updated.EvalIntervalSeconds != existing.EvalIntervalSeconds {
		return fmt.Errorf("%w: eval_interval_seconds cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if !equalStringMaps(existing.Labels, updated.Labels) {
		return fmt.Errorf("%w: labels cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if strings.TrimSpace(updated.RequiredPermission) != strings.TrimSpace(existing.RequiredPermission) {
		return fmt.Errorf("%w: required_permission cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	if AlertConditionOperator(strings.TrimSpace(string(updated.Condition.Operator))) != existing.Condition.Operator {
		return fmt.Errorf("%w: condition.operator cannot be modified", ErrAlertRuleBuiltinProtected)
	}
	return nil
}

// IsActive reports whether the silence is actively suppressing alerts at timestamp at.
func (s AlertSilence) IsActive(at time.Time) bool {
	if s.ExpiredAt != nil && !s.ExpiredAt.After(at) {
		return false
	}
	return !at.Before(s.StartsAt) && at.Before(s.EndsAt)
}

// Status returns the canonical lifecycle label ("active", "pending", or "expired") at timestamp at.
func (s AlertSilence) Status(at time.Time) string {
	if s.ExpiredAt != nil && !s.ExpiredAt.After(at) {
		return "expired"
	}
	if !at.Before(s.EndsAt) {
		return "expired"
	}
	if at.Before(s.StartsAt) {
		return "pending"
	}
	return "active"
}

// Validate normalizes and validates an AlertSilence before persistence.
func (s *AlertSilence) Validate() error {
	if s == nil {
		return errors.New("alert silence is required")
	}

	s.ID = strings.TrimSpace(s.ID)
	s.Comment = strings.TrimSpace(s.Comment)
	s.RuleID = trimOptionalStringPtr(s.RuleID)
	s.DeviceID = trimOptionalStringPtr(s.DeviceID)
	s.AreaID = trimOptionalStringPtr(s.AreaID)

	if s.Comment == "" {
		return errors.New("silence comment is required")
	}
	if utf8.RuneCountInString(s.Comment) > AlertSilenceMaxCommentLength {
		return fmt.Errorf("silence comment exceeds maximum length of %d characters", AlertSilenceMaxCommentLength)
	}
	if containsDisallowedControlChars(s.Comment) {
		return errors.New("silence comment contains disallowed control characters")
	}

	if s.StartsAt.IsZero() || s.EndsAt.IsZero() {
		return errors.New("silence starts_at and ends_at are required")
	}
	if !s.EndsAt.After(s.StartsAt) {
		return errors.New("silence ends_at must be after starts_at")
	}
	if s.EndsAt.Sub(s.StartsAt) > AlertSilenceMaxDuration {
		return fmt.Errorf("silence duration exceeds maximum of %d days", int(AlertSilenceMaxDuration/(24*time.Hour)))
	}

	if len(s.Matchers) > AlertSilenceMaxMatchers {
		return fmt.Errorf("silence matchers exceeds maximum of %d matchers", AlertSilenceMaxMatchers)
	}
	if s.Matchers == nil {
		s.Matchers = []AlertLabelMatcher{}
	}
	for i := range s.Matchers {
		m := &s.Matchers[i]
		m.Name = strings.TrimSpace(m.Name)
		m.Operator = AlertMatcherOperator(strings.TrimSpace(string(m.Operator)))
		if !alertLabelKeyPattern.MatchString(m.Name) {
			return fmt.Errorf("matchers[%d]: invalid label name %q", i, m.Name)
		}
		if containsDisallowedControlChars(m.Value) {
			return fmt.Errorf("matchers[%d]: value contains disallowed control characters", i)
		}
		switch m.Operator {
		case AlertMatcherOpEQ, AlertMatcherOpNEQ:
		case AlertMatcherOpRegex, AlertMatcherOpNotRegex:
			if _, err := regexp.Compile(m.Value); err != nil {
				return fmt.Errorf("matchers[%d]: invalid regex %q: %w", i, m.Value, err)
			}
		default:
			return fmt.Errorf("matchers[%d]: unsupported matcher operator %q", i, m.Operator)
		}
	}

	if s.RuleID == nil && s.DeviceID == nil && s.AreaID == nil && len(s.Matchers) == 0 {
		return errors.New("silence must specify at least one scope (rule_id, device_id, area_id, or matchers)")
	}

	return nil
}

func validateAlertRuleCondition(r *AlertRule) error {
	c := &r.Condition
	c.Operator = AlertConditionOperator(strings.TrimSpace(string(c.Operator)))
	c.LogSourceType = strings.ToLower(strings.TrimSpace(c.LogSourceType))
	c.LogPattern = strings.TrimSpace(c.LogPattern)
	c.GroupBy = strings.ToLower(strings.TrimSpace(c.GroupBy))
	c.LogDeviceID = strings.TrimSpace(c.LogDeviceID)

	switch r.Kind {
	case AlertRuleKindMetric:
		if r.QueryExpr == "" {
			return errors.New("query_expr is required for metric alert rules")
		}
		if c.LogWindowSeconds != 0 || c.LogSourceType != "" || len(c.LogSeverities) > 0 ||
			len(c.LogTopics) > 0 || c.LogPattern != "" || c.GroupBy != "" || c.LogDeviceID != "" {
			return errors.New("log condition fields are not allowed on metric alert rules")
		}
		if c.Operator == AlertConditionOpPresent {
			if c.Threshold != nil || c.ResolveThreshold != nil {
				return errors.New("present operator must not set threshold or resolve_threshold")
			}
			return nil
		}
		return validateThresholdCondition(c)

	case AlertRuleKindLog:
		if c.Operator == AlertConditionOpPresent {
			return errors.New("present operator is not supported for log alert rules")
		}
		if err := validateThresholdCondition(c); err != nil {
			return err
		}
		if c.LogWindowSeconds == 0 {
			c.LogWindowSeconds = AlertRuleDefaultLogWindowSeconds
		}
		if c.LogWindowSeconds < AlertRuleMinLogWindowSeconds || c.LogWindowSeconds > AlertRuleMaxLogWindowSeconds {
			return fmt.Errorf("condition.log_window_seconds must be between %d and %d", AlertRuleMinLogWindowSeconds, AlertRuleMaxLogWindowSeconds)
		}
		switch c.LogSourceType {
		case "", "syslog":
		case "theia_backend", "all":
			if r.RequiredPermission != PermissionMonitoringSystemRead {
				return fmt.Errorf("log_source_type %q requires required_permission %q", c.LogSourceType, PermissionMonitoringSystemRead)
			}
		default:
			return fmt.Errorf("unsupported condition.log_source_type %q", c.LogSourceType)
		}
		if len(c.LogSeverities) > 0 {
			seen := make(map[string]struct{}, len(c.LogSeverities))
			normalized := make([]string, 0, len(c.LogSeverities))
			for _, rawSev := range c.LogSeverities {
				sev := strings.ToLower(strings.TrimSpace(rawSev))
				switch sev {
				case "critical", "error", "warning", "info", "debug":
				default:
					return fmt.Errorf("unsupported condition.log_severities value %q", rawSev)
				}
				if _, dup := seen[sev]; dup {
					continue
				}
				seen[sev] = struct{}{}
				normalized = append(normalized, sev)
			}
			c.LogSeverities = normalized
		}
		if len(c.LogTopics) > 0 {
			seen := make(map[string]struct{}, len(c.LogTopics))
			normalized := make([]string, 0, len(c.LogTopics))
			for _, rawTopic := range c.LogTopics {
				topic := strings.TrimSpace(rawTopic)
				if topic == "" {
					continue
				}
				if containsDisallowedControlChars(topic) {
					return errors.New("condition.log_topics contains disallowed control characters")
				}
				if _, dup := seen[topic]; dup {
					continue
				}
				seen[topic] = struct{}{}
				normalized = append(normalized, topic)
			}
			if len(normalized) > AlertRuleMaxLogTopics {
				return fmt.Errorf("condition.log_topics exceeds maximum of %d topics", AlertRuleMaxLogTopics)
			}
			c.LogTopics = normalized
		}
		if c.LogPattern != "" {
			if len(c.LogPattern) > AlertRuleMaxLogPatternLength {
				return fmt.Errorf("condition.log_pattern exceeds maximum length of %d bytes", AlertRuleMaxLogPatternLength)
			}
			if strings.ContainsRune(c.LogPattern, '\x00') {
				return errors.New("condition.log_pattern contains NUL byte")
			}
			if _, err := regexp.Compile(c.LogPattern); err != nil {
				return fmt.Errorf("condition.log_pattern is invalid regex: %w", err)
			}
		}
		if r.QueryExpr == "" && len(c.LogSeverities) == 0 && len(c.LogTopics) == 0 && c.LogPattern == "" {
			return errors.New("log alert rule requires at least one of query_expr, log_severities, log_topics, or log_pattern")
		}
		switch c.GroupBy {
		case "", "device_id", "hostname", "source_ip", "topic", "severity":
		default:
			return fmt.Errorf("unsupported condition.group_by %q", c.GroupBy)
		}
		if containsDisallowedControlChars(c.LogDeviceID) {
			return errors.New("condition.log_device_id contains disallowed control characters")
		}
		return nil

	default:
		return fmt.Errorf("unsupported alert rule kind %q", r.Kind)
	}
}

func validateThresholdCondition(c *AlertCondition) error {
	switch c.Operator {
	case AlertConditionOpGT, AlertConditionOpGTE, AlertConditionOpLT, AlertConditionOpLTE, AlertConditionOpEQ, AlertConditionOpNEQ:
	default:
		return fmt.Errorf("unsupported condition.operator %q", c.Operator)
	}
	if c.Threshold == nil || !isFiniteFloat(*c.Threshold) {
		return errors.New("condition.threshold must be a finite number")
	}
	if c.ResolveThreshold != nil {
		if !isFiniteFloat(*c.ResolveThreshold) {
			return errors.New("condition.resolve_threshold must be a finite number")
		}
		switch c.Operator {
		case AlertConditionOpGT, AlertConditionOpGTE:
			if *c.ResolveThreshold >= *c.Threshold {
				return errors.New("condition.resolve_threshold must be strictly less than threshold for > and >= operators")
			}
		case AlertConditionOpLT, AlertConditionOpLTE:
			if *c.ResolveThreshold <= *c.Threshold {
				return errors.New("condition.resolve_threshold must be strictly greater than threshold for < and <= operators")
			}
		default:
			return errors.New("condition.resolve_threshold is only supported for >, >=, <, and <= operators")
		}
	}
	return nil
}

func validateAlertStringMap(field string, values map[string]string, maxEntries int) error {
	if len(values) > maxEntries {
		return fmt.Errorf("%s exceeds maximum of %d entries", field, maxEntries)
	}
	for k, v := range values {
		if !alertLabelKeyPattern.MatchString(k) {
			return fmt.Errorf("%s key %q must match ^[a-zA-Z_][a-zA-Z0-9_]{0,63}$", field, k)
		}
		if strings.ContainsRune(v, '\x00') {
			return fmt.Errorf("%s[%q] contains NUL byte", field, k)
		}
	}
	return nil
}

func validateWebhookCustomHeaderName(name string) error {
	if name == "" {
		return errors.New("webhook header name cannot be empty")
	}
	if len(name) > DatasourceMaxHeaderNameLength {
		return fmt.Errorf("webhook header name %q exceeds maximum length of %d bytes", name, DatasourceMaxHeaderNameLength)
	}
	for i := 0; i < len(name); i++ {
		if !isRFC7230TokenChar(name[i]) {
			return fmt.Errorf("webhook header name %q contains invalid HTTP token character", name)
		}
	}
	lower := strings.ToLower(name)
	if _, forbidden := forbiddenDatasourceHeaders[lower]; forbidden {
		return fmt.Errorf("webhook header %q is forbidden", name)
	}
	if _, forbidden := forbiddenWebhookHeaders[lower]; forbidden {
		return fmt.Errorf("webhook header %q is forbidden", name)
	}
	return nil
}

func validateChannelURLSyntax(field, raw string, httpsOnly, allowQuery bool) error {
	if len(raw) > NotificationChannelMaxURLLength {
		return fmt.Errorf("%s exceeds maximum length of %d bytes", field, NotificationChannelMaxURLLength)
	}
	if containsDisallowedControlChars(raw) {
		return fmt.Errorf("%s contains disallowed control characters", field)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid %s: %w", field, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if httpsOnly {
		if scheme != "https" {
			return fmt.Errorf("%s must use https scheme", field)
		}
	} else if scheme != "http" && scheme != "https" {
		return fmt.Errorf("%s must use http or https scheme", field)
	}
	if u.Hostname() == "" {
		return fmt.Errorf("%s must include a hostname", field)
	}
	if u.User != nil {
		return fmt.Errorf("%s must not embed userinfo credentials", field)
	}
	if u.Fragment != "" || u.RawFragment != "" || strings.Contains(raw, "#") {
		return fmt.Errorf("%s must not include fragments", field)
	}
	if !allowQuery && (u.RawQuery != "" || u.ForceQuery) {
		return fmt.Errorf("%s must not include query parameters", field)
	}
	return nil
}

func validateEmailAddress(field, addr string) error {
	if addr == "" {
		return fmt.Errorf("%s cannot be empty", field)
	}
	if containsDisallowedControlChars(addr) {
		return fmt.Errorf("%s contains disallowed control characters", field)
	}
	parsed, err := mail.ParseAddress(addr)
	if err != nil || parsed == nil || strings.TrimSpace(parsed.Address) == "" {
		return fmt.Errorf("%s must be a valid RFC 5322 email address", field)
	}
	return nil
}

func trimOptionalStringPtr(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func equalOptionalStringPtrs(a, b *string) bool {
	na := trimOptionalStringPtr(a)
	nb := trimOptionalStringPtr(b)
	if na == nil && nb == nil {
		return true
	}
	if na == nil || nb == nil {
		return false
	}
	return *na == *nb
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va != vb {
			return false
		}
	}
	return true
}
