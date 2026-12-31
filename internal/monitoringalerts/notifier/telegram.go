package notifier

// This file implements the Telegram Bot API notification driver with plain-text
// formatting, strict TLS verification, and bot-token error redaction.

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
	"unicode"
	"unicode/utf8"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

const telegramMaxTextRunes = 4000

type telegramSendMessagePayload struct {
	ChatID                string `json:"chat_id"`
	MessageThreadID       *int64 `json:"message_thread_id,omitempty"`
	Text                  string `json:"text"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

func (d *Dispatcher) sendTelegram(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	opts deliveryOptions,
) (int, error) {
	chatID := strings.TrimSpace(ch.Config.TelegramChatID)
	if chatID == "" {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "telegram_chat_id is required",
			cause:      ErrInvalidChannel,
		}
	}

	if hasHeaderControlChars(secrets.TelegramBotToken) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "telegram_bot_token is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}
	token := strings.TrimSpace(secrets.TelegramBotToken)
	if token == "" || hasDisallowedTelegramTokenChars(token) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "telegram_bot_token is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}

	apiBase := effectiveTelegramAPIBaseURL(ch.Config.TelegramAPIBaseURL)
	parsedBase, err := security.ValidateHTTPURL(apiBase, d.cfg.URLPolicy)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusBlocked,
			message:    fmt.Sprintf("telegram API base URL rejected: %v", err),
			cause:      err,
		}
	}

	endpoint := parsedBase.String() + "/bot" + token + "/sendMessage"
	payload := telegramSendMessagePayload{
		ChatID:                chatID,
		MessageThreadID:       ch.Config.TelegramThreadID,
		Text:                  formatTelegramPlainText(event),
		DisableWebPagePreview: true,
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to encode telegram message payload",
			cause:      err,
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "failed to construct telegram API request",
			cause:      ErrInvalidChannel,
		}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", webhookUserAgent)

	// Telegram API always enforces certificate verification (TLSSkipVerify is never honored).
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
		// Unwrap nested *url.Error layers and scrub the bot token and URL so credentials never leak.
		inner := unwrapURLError(err)
		dErr := classifyTransportError("telegram API request failed", inner)
		dErr.message = scrubSecrets(
			dErr.message,
			endpoint,
			parsedBase.String(),
			parsedBase.RawQuery,
			token,
			secrets.TelegramBotToken,
		)
		return 0, dErr
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, MaxResponseBodyDrainBytes))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, classifyHTTPStatusError("telegram API", resp.StatusCode)
}

func formatTelegramPlainText(event NotificationEvent) string {
	var b strings.Builder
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

	fmt.Fprintf(&b, "[%s] [%s] %s", stateLabel, severityLabel, ruleName)
	if host := strings.TrimSpace(event.Hostname); host != "" {
		fmt.Fprintf(&b, "\nDevice: %s", host)
	} else if devID := strings.TrimSpace(event.DeviceID); devID != "" {
		fmt.Fprintf(&b, "\nDevice ID: %s", devID)
	}
	if summary := strings.TrimSpace(event.Summary); summary != "" {
		fmt.Fprintf(&b, "\nSummary: %s", summary)
	}
	if desc := strings.TrimSpace(event.Description); desc != "" {
		fmt.Fprintf(&b, "\nDetails: %s", desc)
	}
	if event.Value != nil {
		fmt.Fprintf(&b, "\nValue: %s", strconv.FormatFloat(*event.Value, 'f', -1, 64))
	}
	if !event.Timestamp.IsZero() {
		fmt.Fprintf(&b, "\nTime: %s", event.Timestamp.UTC().Format(time.RFC3339))
	}

	return truncateRunes(b.String(), telegramMaxTextRunes)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

func hasDisallowedTelegramTokenChars(token string) bool {
	for _, r := range token {
		if r < 0x20 || r == 0x7f || unicode.IsSpace(r) || r == '/' || r == '?' || r == '#' {
			return true
		}
	}
	return false
}

func scrubSecret(msg, secret string) string {
	if secret == "" || !strings.Contains(msg, secret) {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[redacted]")
}

func scrubSecrets(msg string, secrets ...string) string {
	for _, secret := range secrets {
		msg = scrubSecret(msg, secret)
	}
	return msg
}
