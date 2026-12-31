package notifier

// This file implements the pure-stdlib SMTP email notification driver using
// security.NewSafeDialContext, strict TLS>=1.2 enforcement, CRLF header injection
// protection, and RFC 5322 plain-text message formatting.

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/security"
)

func (d *Dispatcher) sendEmail(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	_ deliveryOptions,
) (int, error) {
	if hasHeaderControlChars(ch.Config.SMTPHost) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_host is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}
	host := strings.TrimSpace(ch.Config.SMTPHost)
	if host == "" || strings.ContainsAny(host, " \t/:\\@") {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_host is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}

	port := effectiveSMTPPort(ch.Config.SMTPPort)
	if port < 1 || port > 65535 {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_port must be between 1 and 65535",
			cause:      ErrInvalidChannel,
		}
	}

	tlsMode := effectiveSMTPTLSMode(ch.Config.SMTPTLSMode)
	switch tlsMode {
	case domain.SMTPTLSModeStartTLS, domain.SMTPTLSModeTLS, domain.SMTPTLSModeNone:
	default:
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("unsupported smtp_tls_mode %q", ch.Config.SMTPTLSMode),
			cause:      ErrInvalidChannel,
		}
	}

	if hasHeaderControlChars(ch.Config.SMTPUsername) || hasHeaderControlChars(secrets.SMTPPassword) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "SMTP credentials contain disallowed control characters",
			cause:      ErrInvalidChannel,
		}
	}
	username := strings.TrimSpace(ch.Config.SMTPUsername)
	password := secrets.SMTPPassword
	if tlsMode == domain.SMTPTLSModeNone && (username != "" || password != "") {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "SMTP authentication requires TLS or STARTTLS",
			cause:      ErrInvalidChannel,
		}
	}

	if hasHeaderControlChars(ch.Config.SMTPFrom) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_from is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}
	fromRaw := strings.TrimSpace(ch.Config.SMTPFrom)
	if fromRaw == "" {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_from is missing or invalid",
			cause:      ErrInvalidChannel,
		}
	}
	fromAddr, err := mail.ParseAddress(fromRaw)
	if err != nil {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_from is not a valid email address",
			cause:      ErrInvalidChannel,
		}
	}

	if len(ch.Config.SMTPTo) == 0 || len(ch.Config.SMTPTo) > domain.NotificationChannelMaxRecipients {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_to must contain between 1 and 20 recipients",
			cause:      ErrInvalidChannel,
		}
	}

	recipients := make([]*mail.Address, 0, len(ch.Config.SMTPTo))
	for _, rawTo := range ch.Config.SMTPTo {
		if hasHeaderControlChars(rawTo) {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "smtp_to contains an invalid recipient address",
				cause:      ErrInvalidChannel,
			}
		}
		trimmed := strings.TrimSpace(rawTo)
		if trimmed == "" {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "smtp_to contains an invalid recipient address",
				cause:      ErrInvalidChannel,
			}
		}
		parsed, parseErr := mail.ParseAddress(trimmed)
		if parseErr != nil {
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "smtp_to contains a malformed email address",
				cause:      ErrInvalidChannel,
			}
		}
		recipients = append(recipients, parsed)
	}

	if hasHeaderControlChars(ch.Config.SMTPSubjectPrefix) {
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    "smtp_subject_prefix contains disallowed control characters",
			cause:      ErrInvalidChannel,
		}
	}
	subjectPrefix := strings.TrimSpace(ch.Config.SMTPSubjectPrefix)

	safeDial := security.NewSafeDialContext(security.SafeHTTPClientOptions{
		Policy:      d.cfg.URLPolicy,
		DialTimeout: d.cfg.DialTimeout,
		Resolver:    d.cfg.Resolver,
		DialContext: d.cfg.DialContext,
	})

	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := safeDial(ctx, "tcp", addr)
	if err != nil {
		return 0, classifyTransportError("SMTP dial failed", err)
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stopCancel := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer stopCancel()

	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		ServerName:         host,
		InsecureSkipVerify: ch.Config.TLSSkipVerify,
	}

	var client *smtp.Client
	switch tlsMode {
	case domain.SMTPTLSModeTLS:
		tlsConn := tls.Client(conn, tlsCfg)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			_ = conn.Close()
			return 0, classifyTransportError("SMTP implicit TLS handshake failed", err)
		}
		client, err = smtp.NewClient(tlsConn, host)
		if err != nil {
			_ = tlsConn.Close()
			return classifySMTPError("SMTP client initialization failed", err, password)
		}

	case domain.SMTPTLSModeStartTLS:
		client, err = smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return classifySMTPError("SMTP client initialization failed", err, password)
		}
		if ok, _ := client.Extension("STARTTLS"); !ok {
			_ = client.Close()
			return 0, &deliveryError{
				retryable:  false,
				testStatus: TestStatusError,
				message:    "SMTP server does not support STARTTLS (plaintext downgrade refused)",
			}
		}
		if err := client.StartTLS(tlsCfg); err != nil {
			_ = client.Close()
			return classifySMTPError("SMTP STARTTLS handshake failed", err, password)
		}

	case domain.SMTPTLSModeNone:
		client, err = smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return classifySMTPError("SMTP client initialization failed", err, password)
		}
	}

	closed := false
	defer func() {
		if !closed {
			_ = client.Close()
		}
	}()

	if username != "" || password != "" {
		auth := smtp.PlainAuth("", username, password, host)
		if err := client.Auth(auth); err != nil {
			return classifySMTPError("SMTP authentication failed", err, password)
		}
	}

	if err := client.Mail(fromAddr.Address); err != nil {
		return classifySMTPError("SMTP MAIL FROM failed", err, password)
	}
	for _, rcpt := range recipients {
		if err := client.Rcpt(rcpt.Address); err != nil {
			return classifySMTPError("SMTP RCPT TO failed", err, password)
		}
	}

	writer, err := client.Data()
	if err != nil {
		return classifySMTPError("SMTP DATA command failed", err, password)
	}

	message := buildRFC5322EmailMessage(fromAddr, recipients, subjectPrefix, event)
	if _, err := writer.Write([]byte(message)); err != nil {
		_ = writer.Close()
		return classifySMTPError("SMTP message write failed", err, password)
	}
	if err := writer.Close(); err != nil {
		return classifySMTPError("SMTP message commit failed", err, password)
	}

	closed = true
	if err := client.Quit(); err != nil {
		// Some relays close immediately after DATA commit; treat Quit errors only if permanent/protocol.
		_ = client.Close()
	}
	return 250, nil
}

func buildRFC5322EmailMessage(
	from *mail.Address,
	recipients []*mail.Address,
	subjectPrefix string,
	event NotificationEvent,
) string {
	toHeaders := make([]string, 0, len(recipients))
	for _, rcpt := range recipients {
		toHeaders = append(toHeaders, rcpt.String())
	}

	subject := formatEmailSubject(subjectPrefix, event)
	ts := event.Timestamp.UTC()
	if ts.IsZero() {
		ts = time.Now().UTC()
	}

	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\n", from.String())
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(toHeaders, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", subject)
	fmt.Fprintf(&b, "Date: %s\r\n", ts.Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Auto-Submitted: auto-generated\r\n")
	b.WriteString("\r\n")

	body := formatEmailBody(event, ts)
	b.WriteString(body)
	return b.String()
}

func formatEmailSubject(prefix string, event NotificationEvent) string {
	stateLabel := strings.ToUpper(strings.TrimSpace(event.EventType))
	if stateLabel == "" {
		stateLabel = "ALERT"
	}
	severityLabel := strings.ToUpper(strings.TrimSpace(event.Severity))
	if severityLabel == "" {
		severityLabel = "INFO"
	}
	ruleName := sanitizeSingleLineHeader(event.RuleName)
	if ruleName == "" {
		ruleName = "Alert"
	}

	base := fmt.Sprintf("[%s] [%s] %s", stateLabel, severityLabel, ruleName)
	if host := sanitizeSingleLineHeader(event.Hostname); host != "" {
		base += " - " + host
	}
	if prefix != "" {
		return sanitizeSingleLineHeader(prefix) + " " + base
	}
	return base
}

func formatEmailBody(event NotificationEvent, ts time.Time) string {
	var lines []string
	lines = append(lines, fmt.Sprintf("Event: %s", sanitizeEmailText(event.EventType)))
	lines = append(lines, fmt.Sprintf("Severity: %s", sanitizeEmailText(event.Severity)))
	lines = append(lines, fmt.Sprintf("Rule: %s", sanitizeEmailText(event.RuleName)))
	if event.RuleGroup != "" {
		lines = append(lines, fmt.Sprintf("Group: %s", sanitizeEmailText(event.RuleGroup)))
	}
	if event.Hostname != "" {
		lines = append(lines, fmt.Sprintf("Device: %s", sanitizeEmailText(event.Hostname)))
	}
	if event.DeviceID != "" {
		lines = append(lines, fmt.Sprintf("Device ID: %s", sanitizeEmailText(event.DeviceID)))
	}
	if event.Value != nil {
		lines = append(lines, fmt.Sprintf("Value: %s", strconv.FormatFloat(*event.Value, 'f', -1, 64)))
	}
	lines = append(lines, fmt.Sprintf("Timestamp: %s", ts.Format(time.RFC3339)))
	if event.Summary != "" {
		lines = append(lines, "", "Summary:", sanitizeEmailText(event.Summary))
	}
	if event.Description != "" {
		lines = append(lines, "", "Description:", sanitizeEmailText(event.Description))
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}

func sanitizeSingleLineHeader(s string) string {
	replaced := strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(strings.TrimSpace(s))
	return strings.Join(strings.Fields(replaced), " ")
}

func sanitizeEmailText(s string) string {
	cleaned := strings.ReplaceAll(s, "\x00", "")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	return strings.ReplaceAll(cleaned, "\n", "\r\n")
}

func classifySMTPError(prefix string, err error, password string) (int, error) {
	var tpErr *textproto.Error
	if errors.As(err, &tpErr) {
		code := tpErr.Code
		msg := scrubSecret(fmt.Sprintf("%s (SMTP %d): %s", prefix, code, strings.TrimSpace(tpErr.Msg)), password)
		if code >= 500 && code <= 599 {
			testStatus := TestStatusError
			if code == 530 || code == 534 || code == 535 {
				testStatus = TestStatusAuthFailed
			}
			return code, &deliveryError{
				statusCode: code,
				retryable:  false,
				testStatus: testStatus,
				message:    msg,
				cause:      err,
			}
		}
		if code >= 400 && code <= 499 {
			return code, &deliveryError{
				statusCode: code,
				retryable:  true,
				testStatus: TestStatusError,
				message:    msg,
				cause:      err,
			}
		}
		return code, &deliveryError{
			statusCode: code,
			retryable:  false,
			testStatus: TestStatusError,
			message:    msg,
			cause:      err,
		}
	}

	dErr := classifyTransportError(prefix, err)
	dErr.message = scrubSecret(dErr.message, password)
	return 0, dErr
}
