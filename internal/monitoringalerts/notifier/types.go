package notifier

// This file defines the Milestone 6 multi-channel notification event models,
// dispatcher configuration, narrow storage interface, sentinel errors, and
// shared origin-binding secret reuse checks.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

// Notification event types emitted by the evaluator and channel test endpoints.
const (
	EventTypeFiring   = "firing"
	EventTypeResolved = "resolved"
	EventTypeTest     = "test"
)

// Delivery result statuses reported to OnDeliveryResult callbacks.
const (
	DeliveryStatusSent    = "sent"
	DeliveryStatusFailed  = "failed"
	DeliveryStatusDropped = "dropped"
)

// Channel test statuses returned by TestChannel and TestDraftChannel.
const (
	TestStatusOK          = "ok"
	TestStatusAuthFailed  = "auth_failed"
	TestStatusBlocked     = "blocked"
	TestStatusTimeout     = "timeout"
	TestStatusUnreachable = "unreachable"
	TestStatusError       = "error"
)

// Dispatcher and transport default limits.
const (
	DefaultQueueCapacity        = 1024
	DefaultWorkers              = 4
	DefaultChannelTimeout       = 10 * time.Second
	DefaultDialTimeout          = 4 * time.Second
	DefaultTLSHandshakeTimeout  = 4 * time.Second
	DefaultMaxAttempts          = 3
	DefaultShutdownDrainTimeout = 4 * time.Second
	MaxResponseBodyDrainBytes   = 4096
)

// Sentinel errors returned by the notification dispatcher and origin-binding checks.
var (
	ErrChannelNotFound = errors.New("notification channel not found")
	ErrInvalidChannel  = errors.New("invalid notification channel")
	ErrOriginChanged   = errors.New("channel destination origin changed; re-enter secrets to update or test")
)

// NotificationEvent carries the alert rule and incident metadata rendered by channel drivers.
type NotificationEvent struct {
	EventType   string            `json:"event_type"`
	Timestamp   time.Time         `json:"timestamp"`
	RuleID      string            `json:"rule_id"`
	RuleUID     string            `json:"rule_uid"`
	RuleName    string            `json:"rule_name"`
	RuleGroup   string            `json:"rule_group"`
	RuleKind    string            `json:"rule_kind"`
	Fingerprint string            `json:"fingerprint"`
	Severity    string            `json:"severity"`
	State       string            `json:"state"`
	DeviceID    string            `json:"device_id,omitempty"`
	Hostname    string            `json:"hostname,omitempty"`
	Summary     string            `json:"summary"`
	Description string            `json:"description,omitempty"`
	Value       *float64          `json:"value,omitempty"`
	Labels      map[string]string `json:"labels,omitempty"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

// Clone returns a deep copy of NotificationEvent so concurrent deliveries do not share mutable maps.
func (e NotificationEvent) Clone() NotificationEvent {
	cloned := e
	if e.Value != nil {
		v := *e.Value
		cloned.Value = &v
	}
	if e.Labels != nil {
		cloned.Labels = make(map[string]string, len(e.Labels))
		for k, v := range e.Labels {
			cloned.Labels[k] = v
		}
	}
	if e.Annotations != nil {
		cloned.Annotations = make(map[string]string, len(e.Annotations))
		for k, v := range e.Annotations {
			cloned.Annotations[k] = v
		}
	}
	return cloned
}

// DeliveryJob pairs a target channel ID with the notification event to deliver asynchronously.
type DeliveryJob struct {
	ChannelID string
	Event     NotificationEvent
}

// DeliveryResult summarizes the sanitized outcome of a notification delivery attempt sequence.
type DeliveryResult struct {
	ChannelID   string
	ChannelName string
	ChannelType domain.NotificationChannelType
	Event       NotificationEvent
	Status      string
	StatusCode  int
	Attempts    int
	LatencyMS   int64
	Error       string
	OccurredAt  time.Time
}

// ChannelTestResult is the API response model for saved and draft channel test deliveries.
type ChannelTestResult struct {
	OK        bool   `json:"ok"`
	Status    string `json:"status"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message"`
}

// DraftChannelTestInput holds an unsaved or edited channel payload for synchronous test delivery.
type DraftChannelTestInput struct {
	ChannelID   string
	Name        string
	Type        domain.NotificationChannelType
	Config      domain.NotificationChannelConfig
	Secrets     *domain.NotificationChannelSecrets
	ClearSecret bool
}

// ChannelStore is the narrow persistence contract required by Dispatcher to load channels and secrets.
type ChannelStore interface {
	GetNotificationChannelByID(ctx context.Context, id string) (*domain.NotificationChannel, error)
	DecryptNotificationChannelSecrets(ctx context.Context, ch *domain.NotificationChannel) (domain.NotificationChannelSecrets, error)
}

// Config configures the notification dispatcher worker pool, timeouts, retries, and test hooks.
type Config struct {
	Store                ChannelStore
	QueueCapacity        int
	Workers              int
	ChannelTimeout       time.Duration
	DialTimeout          time.Duration
	TLSHandshakeTimeout  time.Duration
	MaxAttempts          int
	RetryDelays          []time.Duration
	ShutdownDrainTimeout time.Duration
	URLPolicy            security.URLPolicy

	// Optional test hooks for deterministic DNS/dialing and delivery observation.
	Resolver         security.IPResolver
	DialContext      func(ctx context.Context, network, addr string) (net.Conn, error)
	OnDeliveryResult func(ctx context.Context, result DeliveryResult)
}

// WithDefaults returns a copy of Config populated with canonical defaults for unset fields.
func (c Config) WithDefaults() Config {
	out := c
	if out.QueueCapacity <= 0 {
		out.QueueCapacity = DefaultQueueCapacity
	}
	if out.Workers <= 0 {
		out.Workers = DefaultWorkers
	}
	if out.ChannelTimeout <= 0 {
		out.ChannelTimeout = DefaultChannelTimeout
	}
	if out.DialTimeout <= 0 {
		out.DialTimeout = DefaultDialTimeout
	}
	if out.TLSHandshakeTimeout <= 0 {
		out.TLSHandshakeTimeout = DefaultTLSHandshakeTimeout
	}
	if out.MaxAttempts <= 0 {
		out.MaxAttempts = DefaultMaxAttempts
	}
	if len(out.RetryDelays) == 0 {
		out.RetryDelays = []time.Duration{
			250 * time.Millisecond,
			1 * time.Second,
			2 * time.Second,
		}
	} else {
		delays := make([]time.Duration, len(out.RetryDelays))
		copy(delays, out.RetryDelays)
		out.RetryDelays = delays
	}
	if out.ShutdownDrainTimeout <= 0 {
		out.ShutdownDrainTimeout = DefaultShutdownDrainTimeout
	}
	if out.URLPolicy == (security.URLPolicy{}) {
		out.URLPolicy = security.ExternalDatasourceURLPolicy()
	}
	return out
}

// CheckChannelSecretOriginBinding verifies that reusing stored secrets from existing on an updated
// channel configuration cannot exfiltrate credentials to a different origin, host/port, or plaintext
// SMTP transport. Both TestDraftChannel and the REST PUT /channels/{id} handler share this guard.
func CheckChannelSecretOriginBinding(
	existing domain.NotificationChannel,
	updatedType domain.NotificationChannelType,
	updatedConfig domain.NotificationChannelConfig,
) error {
	existingType := domain.NotificationChannelType(strings.ToLower(strings.TrimSpace(string(existing.Type))))
	targetType := domain.NotificationChannelType(strings.ToLower(strings.TrimSpace(string(updatedType))))

	if existingType != targetType {
		return fmt.Errorf("%w: channel type changed from %s to %s", ErrOriginChanged, existingType, targetType)
	}

	switch existingType {
	case domain.NotificationChannelTypeWebhook:
		if !security.SameHTTPOrigin(existing.Config.WebhookURL, updatedConfig.WebhookURL) {
			return fmt.Errorf("%w: webhook origin changed", ErrOriginChanged)
		}
		return nil

	case domain.NotificationChannelTypeTelegram:
		existingBase := effectiveTelegramAPIBaseURL(existing.Config.TelegramAPIBaseURL)
		updatedBase := effectiveTelegramAPIBaseURL(updatedConfig.TelegramAPIBaseURL)
		if !security.SameHTTPOrigin(existingBase, updatedBase) {
			return fmt.Errorf("%w: telegram API base URL origin changed", ErrOriginChanged)
		}
		return nil

	case domain.NotificationChannelTypeEmail:
		existingHost := normalizeSMTPHost(existing.Config.SMTPHost)
		updatedHost := normalizeSMTPHost(updatedConfig.SMTPHost)
		existingPort := effectiveSMTPPort(existing.Config.SMTPPort)
		updatedPort := effectiveSMTPPort(updatedConfig.SMTPPort)
		if existingHost == "" || updatedHost == "" || !strings.EqualFold(existingHost, updatedHost) || existingPort != updatedPort {
			return fmt.Errorf("%w: SMTP host or port changed", ErrOriginChanged)
		}
		existingTLS := effectiveSMTPTLSMode(existing.Config.SMTPTLSMode)
		updatedTLS := effectiveSMTPTLSMode(updatedConfig.SMTPTLSMode)
		if existingTLS != domain.SMTPTLSModeNone && updatedTLS == domain.SMTPTLSModeNone {
			return fmt.Errorf("%w: SMTP TLS mode cannot be downgraded to none while reusing stored secrets", ErrOriginChanged)
		}
		return nil

	case domain.NotificationChannelTypeSlack:
		// Slack webhook URL itself is stored in encrypted secrets; non-secret config holds display fields only.
		return nil

	default:
		return fmt.Errorf("%w: unsupported channel type %q", ErrInvalidChannel, updatedType)
	}
}

func effectiveTelegramAPIBaseURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return domain.TelegramDefaultAPIBaseURL
	}
	return trimmed
}

func normalizeSMTPHost(host string) string {
	return strings.TrimRight(strings.TrimSpace(host), ".")
}

func effectiveSMTPPort(port int) int {
	if port <= 0 {
		return domain.SMTPDefaultPort
	}
	return port
}

func effectiveSMTPTLSMode(mode string) string {
	normalized := strings.ToLower(strings.TrimSpace(mode))
	if normalized == "" {
		return domain.SMTPTLSModeStartTLS
	}
	return normalized
}

// deliveryError captures sanitized error details alongside retryability and test status classification.
type deliveryError struct {
	statusCode int
	retryable  bool
	testStatus string
	message    string
	cause      error
}

func (e *deliveryError) Error() string {
	return e.message
}

func (e *deliveryError) Unwrap() error {
	return e.cause
}

type deliveryOptions struct {
	maxAttempts int
}
