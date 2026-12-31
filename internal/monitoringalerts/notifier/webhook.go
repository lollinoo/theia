package notifier

// This file implements the SSRF-hardened generic HTTP webhook notification driver
// with HMAC-SHA256 payload signing, secret Authorization header support, and URL redaction.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

const webhookUserAgent = "Theia-Alerting/1.0"

var reservedWebhookHeaderKeys = map[string]struct{}{
	"authorization":         {},
	"host":                  {},
	"content-type":          {},
	"x-theia-signature-256": {},
	"x-theia-event":         {},
	"user-agent":            {},
}

type webhookPayload struct {
	Event     string                 `json:"event"`
	Timestamp string                 `json:"timestamp"`
	Rule      webhookRulePayload     `json:"rule"`
	Incident  webhookIncidentPayload `json:"incident"`
}

type webhookRulePayload struct {
	ID    string `json:"id"`
	UID   string `json:"uid"`
	Name  string `json:"name"`
	Group string `json:"group"`
	Kind  string `json:"kind"`
}

type webhookIncidentPayload struct {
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

func (d *Dispatcher) sendWebhook(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	opts deliveryOptions,
) (int, error) {
	parsedURL, err := security.ValidateWebhookURL(ch.Config.WebhookURL, d.cfg.URLPolicy)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusBlocked,
			message:    fmt.Sprintf("webhook URL rejected: %v", err),
			cause:      err,
		}
	}

	method := strings.ToUpper(strings.TrimSpace(ch.Config.WebhookMethod))
	if method == "" {
		method = http.MethodPost
	}
	if method != http.MethodPost && method != http.MethodPut {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("unsupported webhook method %q", method),
			cause:      ErrInvalidChannel,
		}
	}

	payload := webhookPayload{
		Event:     event.EventType,
		Timestamp: event.Timestamp.UTC().Format(time.RFC3339Nano),
		Rule: webhookRulePayload{
			ID:    event.RuleID,
			UID:   event.RuleUID,
			Name:  event.RuleName,
			Group: event.RuleGroup,
			Kind:  event.RuleKind,
		},
		Incident: webhookIncidentPayload{
			Fingerprint: event.Fingerprint,
			Severity:    event.Severity,
			State:       event.State,
			DeviceID:    event.DeviceID,
			Hostname:    event.Hostname,
			Summary:     event.Summary,
			Description: event.Description,
			Value:       event.Value,
			Labels:      event.Labels,
			Annotations: event.Annotations,
		},
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to encode webhook payload",
			cause:      err,
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, parsedURL.String(), bytes.NewReader(rawBody))
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to construct webhook HTTP request",
			cause:      ErrInvalidChannel,
		}
	}

	for rawKey, val := range ch.Config.WebhookHeaders {
		if hasHeaderControlChars(rawKey) || hasHeaderControlChars(val) {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "webhook custom header contains disallowed characters",
				cause:      ErrInvalidChannel,
			}
		}
		key := strings.TrimSpace(rawKey)
		if key == "" {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "webhook custom header contains disallowed characters",
				cause:      ErrInvalidChannel,
			}
		}
		if _, reserved := reservedWebhookHeaderKeys[strings.ToLower(key)]; reserved {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    fmt.Sprintf("webhook custom header %q is reserved", key),
				cause:      ErrInvalidChannel,
			}
		}
		req.Header.Set(key, val)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", webhookUserAgent)
	req.Header.Set("X-Theia-Event", event.EventType)

	if secrets.WebhookSecret != "" {
		mac := hmac.New(sha256.New, []byte(secrets.WebhookSecret))
		_, _ = mac.Write(rawBody)
		req.Header.Set("X-Theia-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	if hasHeaderControlChars(secrets.WebhookAuthHeader) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "webhook authorization header contains disallowed characters",
			cause:      ErrInvalidChannel,
		}
	}
	if authHeader := strings.TrimSpace(secrets.WebhookAuthHeader); authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}

	client := security.NewSafeHTTPClient(security.SafeHTTPClientOptions{
		Policy:              d.cfg.URLPolicy,
		NoClientTimeout:     true,
		DialTimeout:         d.cfg.DialTimeout,
		TLSHandshakeTimeout: d.cfg.TLSHandshakeTimeout,
		TLSSkipVerify:       ch.Config.TLSSkipVerify,
		DisableKeepAlives:   true,
		Resolver:            d.cfg.Resolver,
		DialContext:         d.cfg.DialContext,
	})
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		// Unwrap nested *url.Error layers and scrub URL/query/secrets so credentials never leak into history or logs.
		inner := unwrapURLError(err)
		redacted := security.RedactURLForLog(parsedURL.String())
		dErr := classifyTransportError(fmt.Sprintf("webhook request to %s failed", redacted), inner)
		dErr.message = scrubSecrets(
			dErr.message,
			parsedURL.String(),
			ch.Config.WebhookURL,
			parsedURL.RawQuery,
			secrets.WebhookAuthHeader,
			secrets.WebhookSecret,
		)
		return 0, dErr
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBodyDrainBytes))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, classifyHTTPStatusError("webhook endpoint", resp.StatusCode)
}

func unwrapURLError(err error) error {
	for {
		var urlErr *url.Error
		if !errors.As(err, &urlErr) || urlErr.Err == nil {
			return err
		}
		err = urlErr.Err
	}
}

func hasHeaderControlChars(s string) bool {
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\x00' {
			return true
		}
	}
	return false
}
