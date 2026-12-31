package notifier

// This file implements the Slack Incoming Webhook notification driver with
// HTTPS-only SSRF validation, severity-colored attachments, and URL secret redaction.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

type slackWebhookPayload struct {
	Text        string            `json:"text"`
	Channel     string            `json:"channel,omitempty"`
	Username    string            `json:"username,omitempty"`
	Attachments []slackAttachment `json:"attachments"`
}

type slackAttachment struct {
	Color  string       `json:"color"`
	Blocks []slackBlock `json:"blocks"`
}

type slackBlock struct {
	Type     string           `json:"type"`
	Text     *slackTextObject `json:"text,omitempty"`
	Fields   []slackTextObject `json:"fields,omitempty"`
	Elements []slackTextObject `json:"elements,omitempty"`
}

type slackTextObject struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func (d *Dispatcher) sendSlack(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	opts deliveryOptions,
) (int, error) {
	rawURL := strings.TrimSpace(secrets.SlackWebhookURL)
	if rawURL == "" {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "slack_webhook_url is required",
			cause:      ErrInvalidChannel,
		}
	}

	parsedURL, err := security.ValidateWebhookURL(rawURL, d.cfg.URLPolicy)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusBlocked,
			message:    fmt.Sprintf("slack webhook URL rejected: %v", err),
			cause:      err,
		}
	}
	if parsedURL.Scheme != "https" {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusBlocked,
			message:    "slack webhook URL must use https",
			cause:      security.ErrInvalidURL,
		}
	}

	payload := buildSlackPayload(ch.Config, event)
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to encode slack webhook payload",
			cause:      err,
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, parsedURL.String(), bytes.NewReader(rawBody))
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to construct slack webhook request",
			cause:      ErrInvalidChannel,
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", webhookUserAgent)

	// Slack incoming webhooks always enforce strict TLS verification.
	client := security.NewSafeHTTPClient(security.SafeHTTPClientOptions{
		Policy:              d.cfg.URLPolicy,
		NoClientTimeout:     true,
		DialTimeout:         d.cfg.DialTimeout,
		TLSHandshakeTimeout: d.cfg.TLSHandshakeTimeout,
		TLSSkipVerify:       false,
		DisableKeepAlives:   true,
		Resolver:            d.cfg.Resolver,
		DialContext:         d.cfg.DialContext,
	})
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	if err != nil {
		// Unwrap nested *url.Error layers and scrub both normalized and raw Slack webhook URLs.
		inner := unwrapURLError(err)
		dErr := classifyTransportError("slack webhook request failed", inner)
		dErr.message = scrubSecrets(
			dErr.message,
			parsedURL.String(),
			rawURL,
			secrets.SlackWebhookURL,
			parsedURL.RawQuery,
		)
		return 0, dErr
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBodyDrainBytes))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, classifyHTTPStatusError("slack webhook", resp.StatusCode)
}

func buildSlackPayload(cfg domain.NotificationChannelConfig, event NotificationEvent) slackWebhookPayload {
	stateLabel := strings.ToUpper(strings.TrimSpace(event.EventType))
	if stateLabel == "" {
		stateLabel = "ALERT"
	}
	severityLabel := strings.ToUpper(strings.TrimSpace(event.Severity))
	if severityLabel == "" {
		severityLabel = "INFO"
	}
	ruleName := strings.TrimSpace(event.RuleName)
	if ruleName == "" {
		ruleName = "Alert"
	}

	headerText := truncateRunes(fmt.Sprintf("[%s] %s", stateLabel, ruleName), 150)
	fallback := fmt.Sprintf("[%s] [%s] %s", stateLabel, severityLabel, ruleName)
	if summary := strings.TrimSpace(event.Summary); summary != "" {
		fallback += " — " + summary
	}

	fields := []slackTextObject{
		{Type: "mrkdwn", Text: fmt.Sprintf("*Severity:*\n%s", severityLabel)},
		{Type: "mrkdwn", Text: fmt.Sprintf("*State:*\n%s", stateLabel)},
	}
	if host := strings.TrimSpace(event.Hostname); host != "" {
		fields = append(fields, slackTextObject{Type: "mrkdwn", Text: fmt.Sprintf("*Device:*\n%s", host)})
	} else if devID := strings.TrimSpace(event.DeviceID); devID != "" {
		fields = append(fields, slackTextObject{Type: "mrkdwn", Text: fmt.Sprintf("*Device ID:*\n%s", devID)})
	}
	if event.Value != nil {
		fields = append(fields, slackTextObject{
			Type: "mrkdwn",
			Text: fmt.Sprintf("*Value:*\n%s", strconv.FormatFloat(*event.Value, 'f', -1, 64)),
		})
	}

	blocks := []slackBlock{
		{
			Type: "header",
			Text: &slackTextObject{Type: "plain_text", Text: headerText},
		},
		{
			Type:   "section",
			Fields: fields,
		},
	}

	summaryParts := make([]string, 0, 2)
	if summary := strings.TrimSpace(event.Summary); summary != "" {
		summaryParts = append(summaryParts, summary)
	}
	if desc := strings.TrimSpace(event.Description); desc != "" {
		summaryParts = append(summaryParts, desc)
	}
	if len(summaryParts) > 0 {
		blocks = append(blocks, slackBlock{
			Type: "section",
			Text: &slackTextObject{
				Type: "plain_text",
				Text: truncateRunes(strings.Join(summaryParts, "\n"), 2900),
			},
		})
	}

	contextText := "Theia Alerting"
	if !event.Timestamp.IsZero() {
		contextText = fmt.Sprintf("Theia Alerting • %s", event.Timestamp.UTC().Format(time.RFC3339))
	}
	blocks = append(blocks, slackBlock{
		Type: "context",
		Elements: []slackTextObject{
			{Type: "plain_text", Text: contextText},
		},
	})

	return slackWebhookPayload{
		Text:     fallback,
		Channel:  strings.TrimSpace(cfg.SlackChannel),
		Username: strings.TrimSpace(cfg.SlackUsername),
		Attachments: []slackAttachment{
			{
				Color:  slackSeverityColor(event.EventType, event.Severity),
				Blocks: blocks,
			},
		},
	}
}

func slackSeverityColor(eventType, severity string) string {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case EventTypeResolved:
		return "#16a34a"
	case EventTypeTest:
		return "#2563eb"
	}
	switch strings.ToLower(strings.TrimSpace(severity)) {
	case string(domain.AlertSeverityCritical):
		return "#e11d48"
	case string(domain.AlertSeverityWarning):
		return "#d97706"
	default:
		return "#2563eb"
	}
}
