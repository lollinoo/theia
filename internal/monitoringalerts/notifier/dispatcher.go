package notifier

// This file implements the bounded async multi-channel notification dispatcher,
// retry/backoff delivery loop, graceful shutdown drain, and channel test flows.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/security"
)

// Dispatcher manages bounded asynchronous notification delivery workers and synchronous test sends.
type Dispatcher struct {
	cfg   Config
	queue chan DeliveryJob

	mu        sync.Mutex
	started   bool
	stopped   bool
	startOnce sync.Once
	stopOnce  sync.Once

	runCtx    context.Context
	runCancel context.CancelFunc
	wg        sync.WaitGroup
}

// NewDispatcher creates a Dispatcher configured with defaults for any unset fields.
func NewDispatcher(cfg Config) *Dispatcher {
	resolved := cfg.WithDefaults()
	runCtx, runCancel := context.WithCancel(context.Background())
	return &Dispatcher{
		cfg:       resolved,
		queue:     make(chan DeliveryJob, resolved.QueueCapacity),
		runCtx:    runCtx,
		runCancel: runCancel,
	}
}

// Start launches the background worker pool. Calling Start multiple times or after Stop is a no-op.
func (d *Dispatcher) Start() {
	d.startOnce.Do(func() {
		d.mu.Lock()
		if d.stopped {
			d.mu.Unlock()
			return
		}
		d.started = true
		d.mu.Unlock()

		for i := 0; i < d.cfg.Workers; i++ {
			d.wg.Add(1)
			go d.workerLoop()
		}
	})
}

// Stop stops accepting new jobs and drains queued/in-flight deliveries up to ShutdownDrainTimeout.
// It is sync.Once-safe and satisfies the no-arg runtimeStopper lifecycle contract.
func (d *Dispatcher) Stop() {
	d.stopOnce.Do(func() {
		d.mu.Lock()
		d.stopped = true
		wasStarted := d.started
		close(d.queue)
		d.mu.Unlock()

		if !wasStarted {
			d.runCancel()
			return
		}

		done := make(chan struct{})
		go func() {
			d.wg.Wait()
			close(done)
		}()

		timer := time.NewTimer(d.cfg.ShutdownDrainTimeout)
		defer timer.Stop()

		select {
		case <-done:
			d.runCancel()
		case <-timer.C:
			logging.Warnf("monitoring alerts notifier shutdown drain timed out after %s; cancelling in-flight deliveries", d.cfg.ShutdownDrainTimeout)
			d.runCancel()
			cancelTimer := time.NewTimer(2 * time.Second)
			defer cancelTimer.Stop()
			select {
			case <-done:
			case <-cancelTimer.C:
				logging.Warnf("monitoring alerts notifier workers did not exit within 2s after cancel")
			}
		}
	})
}

// Enqueue attempts a non-blocking enqueue of a notification delivery job.
// If the dispatcher is stopped or the queue is full, it reports a dropped DeliveryResult and returns false.
func (d *Dispatcher) Enqueue(job DeliveryJob) bool {
	job.ChannelID = strings.TrimSpace(job.ChannelID)
	job.Event = job.Event.Clone()

	d.mu.Lock()
	if d.stopped {
		d.mu.Unlock()
		d.reportDropped(job, "notification dispatcher stopped")
		return false
	}
	select {
	case d.queue <- job:
		d.mu.Unlock()
		return true
	default:
		d.mu.Unlock()
		logging.Warnf(
			"monitoring alerts notifier queue full: dropping channel_id=%s rule_id=%s fingerprint=%s",
			job.ChannelID,
			job.Event.RuleID,
			job.Event.Fingerprint,
		)
		d.reportDropped(job, "notification queue full")
		return false
	}
}

func (d *Dispatcher) reportDropped(job DeliveryJob, reason string) {
	if d.cfg.OnDeliveryResult == nil {
		return
	}
	result := DeliveryResult{
		ChannelID:  job.ChannelID,
		Event:      job.Event.Clone(),
		Status:     DeliveryStatusDropped,
		Error:      reason,
		OccurredAt: time.Now().UTC(),
	}
	d.cfg.OnDeliveryResult(context.Background(), result)
}

func (d *Dispatcher) workerLoop() {
	defer d.wg.Done()
	for {
		if d.runCtx.Err() != nil {
			return
		}
		job, ok := <-d.queue
		if !ok {
			return
		}
		if d.runCtx.Err() != nil {
			return
		}
		result := d.processJob(d.runCtx, job)
		if d.runCtx.Err() != nil {
			return
		}
		if d.cfg.OnDeliveryResult != nil {
			d.cfg.OnDeliveryResult(d.runCtx, result)
		}
	}
}

func (d *Dispatcher) processJob(ctx context.Context, job DeliveryJob) DeliveryResult {
	started := time.Now().UTC()
	if d.cfg.Store == nil {
		return DeliveryResult{
			ChannelID:  job.ChannelID,
			Event:      job.Event.Clone(),
			Status:     DeliveryStatusFailed,
			Error:      "notification channel store is not configured",
			OccurredAt: started,
		}
	}

	lookupCtx, cancel := context.WithTimeout(ctx, d.cfg.ChannelTimeout)
	defer cancel()

	ch, err := d.cfg.Store.GetNotificationChannelByID(lookupCtx, job.ChannelID)
	if err != nil {
		msg := "failed to load notification channel"
		if errors.Is(err, domain.ErrNotificationChannelNotFound) || errors.Is(err, ErrChannelNotFound) {
			msg = ErrChannelNotFound.Error()
		}
		return DeliveryResult{
			ChannelID:  job.ChannelID,
			Event:      job.Event.Clone(),
			Status:     DeliveryStatusFailed,
			LatencyMS:  time.Since(started).Milliseconds(),
			Error:      msg,
			OccurredAt: time.Now().UTC(),
		}
	}
	if ch == nil {
		return DeliveryResult{
			ChannelID:  job.ChannelID,
			Event:      job.Event.Clone(),
			Status:     DeliveryStatusFailed,
			LatencyMS:  time.Since(started).Milliseconds(),
			Error:      ErrChannelNotFound.Error(),
			OccurredAt: time.Now().UTC(),
		}
	}
	if !ch.Enabled {
		return DeliveryResult{
			ChannelID:   ch.ID,
			ChannelName: ch.Name,
			ChannelType: ch.Type,
			Event:       job.Event.Clone(),
			Status:      DeliveryStatusDropped,
			LatencyMS:   time.Since(started).Milliseconds(),
			Error:       "notification channel is disabled",
			OccurredAt:  time.Now().UTC(),
		}
	}

	secrets, err := d.cfg.Store.DecryptNotificationChannelSecrets(lookupCtx, ch)
	if err != nil {
		return DeliveryResult{
			ChannelID:   ch.ID,
			ChannelName: ch.Name,
			ChannelType: ch.Type,
			Event:       job.Event.Clone(),
			Status:      DeliveryStatusFailed,
			LatencyMS:   time.Since(started).Milliseconds(),
			Error:       "failed to decrypt notification channel secrets",
			OccurredAt:  time.Now().UTC(),
		}
	}

	return d.SendSync(ctx, *ch, secrets, job.Event)
}

// SendSync delivers an event synchronously to ch using the configured timeout and retry policy.
func (d *Dispatcher) SendSync(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
) DeliveryResult {
	return d.sendWithOptions(ctx, ch, secrets, event, deliveryOptions{
		maxAttempts: d.cfg.MaxAttempts,
	})
}

func (d *Dispatcher) sendWithOptions(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	opts deliveryOptions,
) DeliveryResult {
	if ctx == nil {
		ctx = context.Background()
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	if strings.TrimSpace(event.EventType) == "" {
		event.EventType = EventTypeFiring
	}

	started := time.Now()
	maxAttempts := opts.maxAttempts
	if maxAttempts <= 0 {
		maxAttempts = d.cfg.MaxAttempts
	}

	deliveryCtx, cancel := context.WithTimeout(ctx, d.cfg.ChannelTimeout)
	defer cancel()

	var (
		lastErr  error
		lastCode int
		attempts int
	)

	for attempt := 1; attempt <= maxAttempts; attempt++ {
		attempts = attempt
		statusCode, err := d.deliverOnce(deliveryCtx, ch, secrets, event, opts)
		lastCode = statusCode
		if err == nil {
			return DeliveryResult{
				ChannelID:   ch.ID,
				ChannelName: ch.Name,
				ChannelType: ch.Type,
				Event:       event.Clone(),
				Status:      DeliveryStatusSent,
				StatusCode:  statusCode,
				Attempts:    attempts,
				LatencyMS:   time.Since(started).Milliseconds(),
				OccurredAt:  time.Now().UTC(),
			}
		}

		lastErr = err
		if attempt >= maxAttempts || !isRetryableError(err) || deliveryCtx.Err() != nil {
			break
		}

		delay := d.retryDelayForAttempt(attempt)
		if !sleepWithContext(deliveryCtx, delay) {
			if deliveryCtx.Err() != nil {
				lastErr = deliveryCtx.Err()
			}
			break
		}
	}

	return DeliveryResult{
		ChannelID:   ch.ID,
		ChannelName: ch.Name,
		ChannelType: ch.Type,
		Event:       event.Clone(),
		Status:      DeliveryStatusFailed,
		StatusCode:  lastCode,
		Attempts:    attempts,
		LatencyMS:   time.Since(started).Milliseconds(),
		Error:       sanitizeDeliveryErrorMessage(lastErr),
		OccurredAt:  time.Now().UTC(),
	}
}

func (d *Dispatcher) deliverOnce(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
	event NotificationEvent,
	opts deliveryOptions,
) (int, error) {
	chType := domain.NotificationChannelType(strings.ToLower(strings.TrimSpace(string(ch.Type))))
	switch chType {
	case domain.NotificationChannelTypeWebhook:
		return d.sendWebhook(ctx, ch, secrets, event, opts)
	case domain.NotificationChannelTypeTelegram:
		return d.sendTelegram(ctx, ch, secrets, event, opts)
	case domain.NotificationChannelTypeSlack:
		return d.sendSlack(ctx, ch, secrets, event, opts)
	case domain.NotificationChannelTypeEmail:
		return d.sendEmail(ctx, ch, secrets, event, opts)
	default:
		return 0, &deliveryError{
			retryable:  false,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("unsupported notification channel type %q", ch.Type),
			cause:      ErrInvalidChannel,
		}
	}
}

// TestChannel loads a persisted channel and its secrets and performs a synchronous test delivery.
func (d *Dispatcher) TestChannel(ctx context.Context, channelID string) (ChannelTestResult, error) {
	if d.cfg.Store == nil {
		return ChannelTestResult{}, errors.New("notification channel store is not configured")
	}
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return ChannelTestResult{}, fmt.Errorf("%w: channel id is required", ErrInvalidChannel)
	}

	ch, err := d.cfg.Store.GetNotificationChannelByID(ctx, channelID)
	if err != nil {
		if errors.Is(err, domain.ErrNotificationChannelNotFound) || errors.Is(err, ErrChannelNotFound) {
			return ChannelTestResult{}, ErrChannelNotFound
		}
		return ChannelTestResult{}, err
	}
	if ch == nil {
		return ChannelTestResult{}, ErrChannelNotFound
	}

	secrets, err := d.cfg.Store.DecryptNotificationChannelSecrets(ctx, ch)
	if err != nil {
		return ChannelTestResult{}, fmt.Errorf("failed to decrypt channel secrets: %w", err)
	}

	return d.runTestDelivery(ctx, *ch, secrets), nil
}

// TestDraftChannel validates a draft channel configuration (reusing stored secrets only after
// passing CheckChannelSecretOriginBinding when ChannelID is set) and performs a synchronous test send.
func (d *Dispatcher) TestDraftChannel(ctx context.Context, input DraftChannelTestInput) (ChannelTestResult, error) {
	draftName := strings.TrimSpace(input.Name)
	if draftName == "" {
		draftName = "Draft Channel"
	}

	draft := domain.NotificationChannel{
		ID:      strings.TrimSpace(input.ChannelID),
		Name:    draftName,
		Type:    input.Type,
		Enabled: true,
		Config:  input.Config.Clone(),
	}
	if err := draft.Validate(); err != nil {
		return ChannelTestResult{}, fmt.Errorf("%w: %v", ErrInvalidChannel, err)
	}

	var secrets domain.NotificationChannelSecrets
	if input.Secrets != nil {
		secrets = input.Secrets.Clone()
	}

	if draft.ID != "" && !input.ClearSecret && needsStoredSecretReuse(draft.Type, secrets) {
		if d.cfg.Store == nil {
			return ChannelTestResult{}, errors.New("notification channel store is not configured")
		}
		existing, err := d.cfg.Store.GetNotificationChannelByID(ctx, draft.ID)
		if err != nil {
			if errors.Is(err, domain.ErrNotificationChannelNotFound) || errors.Is(err, ErrChannelNotFound) {
				return ChannelTestResult{}, ErrChannelNotFound
			}
			return ChannelTestResult{}, err
		}
		if existing == nil {
			return ChannelTestResult{}, ErrChannelNotFound
		}

		stored, err := d.cfg.Store.DecryptNotificationChannelSecrets(ctx, existing)
		if err != nil {
			return ChannelTestResult{}, fmt.Errorf("failed to decrypt channel secrets: %w", err)
		}
		if !stored.IsEmpty() &&
			(!strings.EqualFold(strings.TrimSpace(string(existing.Type)), strings.TrimSpace(string(draft.Type))) ||
				reusesStoredSecret(draft.Type, secrets, stored)) {
			if err := CheckChannelSecretOriginBinding(*existing, draft.Type, draft.Config); err != nil {
				return ChannelTestResult{}, err
			}
			secrets = mergeOmittedSecrets(draft.Type, secrets, stored)
		}
	}

	normalizedSecrets, err := secrets.NormalizeAndValidate(draft.Type)
	if err != nil {
		return ChannelTestResult{}, fmt.Errorf("%w: %v", ErrInvalidChannel, err)
	}
	if err := normalizedSecrets.ValidateWithConfig(draft.Type, draft.Config); err != nil {
		return ChannelTestResult{}, fmt.Errorf("%w: %v", ErrInvalidChannel, err)
	}

	return d.runTestDelivery(ctx, draft, normalizedSecrets), nil
}

func (d *Dispatcher) runTestDelivery(
	ctx context.Context,
	ch domain.NotificationChannel,
	secrets domain.NotificationChannelSecrets,
) ChannelTestResult {
	event := buildTestNotificationEvent(ch)
	started := time.Now()

	deliveryCtx, cancel := context.WithTimeout(ctx, d.cfg.ChannelTimeout)
	defer cancel()

	_, err := d.deliverOnce(deliveryCtx, ch, secrets, event, deliveryOptions{
		maxAttempts: 1,
	})
	latencyMS := time.Since(started).Milliseconds()
	if err == nil {
		return ChannelTestResult{
			OK:        true,
			Status:    TestStatusOK,
			LatencyMS: latencyMS,
			Message:   "Test notification delivered successfully",
		}
	}

	return ChannelTestResult{
		OK:        false,
		Status:    classifyTestStatus(err),
		LatencyMS: latencyMS,
		Message:   sanitizeDeliveryErrorMessage(err),
	}
}

func buildTestNotificationEvent(ch domain.NotificationChannel) NotificationEvent {
	now := time.Now().UTC()
	return NotificationEvent{
		EventType:   EventTypeTest,
		Timestamp:   now,
		RuleID:      "test",
		RuleUID:     "theia-test-notification",
		RuleName:    "Theia Test Notification",
		RuleGroup:   "theia_test",
		RuleKind:    string(domain.AlertRuleKindMetric),
		Fingerprint: "test-notification",
		Severity:    string(domain.AlertSeverityInfo),
		State:       EventTypeTest,
		Summary:     fmt.Sprintf("Test notification for channel %q from Theia Alerting", ch.Name),
		Description: "This is a test delivery triggered from Theia to verify channel connectivity and credentials.",
		Labels: map[string]string{
			"source":  "theia",
			"channel": ch.Name,
		},
		Annotations: map[string]string{
			"summary": fmt.Sprintf("Test notification for channel %q from Theia Alerting", ch.Name),
		},
	}
}

func needsStoredSecretReuse(chType domain.NotificationChannelType, secrets domain.NotificationChannelSecrets) bool {
	switch chType {
	case domain.NotificationChannelTypeWebhook:
		return secrets.WebhookAuthHeader == "" || secrets.WebhookSecret == ""
	case domain.NotificationChannelTypeTelegram:
		return secrets.TelegramBotToken == ""
	case domain.NotificationChannelTypeEmail:
		return secrets.SMTPPassword == ""
	case domain.NotificationChannelTypeSlack:
		return secrets.SlackWebhookURL == ""
	default:
		return false
	}
}

func reusesStoredSecret(
	chType domain.NotificationChannelType,
	incoming domain.NotificationChannelSecrets,
	stored domain.NotificationChannelSecrets,
) bool {
	switch chType {
	case domain.NotificationChannelTypeWebhook:
		return (incoming.WebhookAuthHeader == "" && stored.WebhookAuthHeader != "") ||
			(incoming.WebhookSecret == "" && stored.WebhookSecret != "")
	case domain.NotificationChannelTypeTelegram:
		return incoming.TelegramBotToken == "" && stored.TelegramBotToken != ""
	case domain.NotificationChannelTypeEmail:
		return incoming.SMTPPassword == "" && stored.SMTPPassword != ""
	case domain.NotificationChannelTypeSlack:
		return incoming.SlackWebhookURL == "" && stored.SlackWebhookURL != ""
	default:
		return false
	}
}

func mergeOmittedSecrets(
	chType domain.NotificationChannelType,
	incoming domain.NotificationChannelSecrets,
	stored domain.NotificationChannelSecrets,
) domain.NotificationChannelSecrets {
	merged := incoming
	switch chType {
	case domain.NotificationChannelTypeWebhook:
		if merged.WebhookAuthHeader == "" {
			merged.WebhookAuthHeader = stored.WebhookAuthHeader
		}
		if merged.WebhookSecret == "" {
			merged.WebhookSecret = stored.WebhookSecret
		}
	case domain.NotificationChannelTypeTelegram:
		if merged.TelegramBotToken == "" {
			merged.TelegramBotToken = stored.TelegramBotToken
		}
	case domain.NotificationChannelTypeEmail:
		if merged.SMTPPassword == "" {
			merged.SMTPPassword = stored.SMTPPassword
		}
	case domain.NotificationChannelTypeSlack:
		if merged.SlackWebhookURL == "" {
			merged.SlackWebhookURL = stored.SlackWebhookURL
		}
	}
	return merged
}

func (d *Dispatcher) retryDelayForAttempt(attempt int) time.Duration {
	if len(d.cfg.RetryDelays) == 0 {
		return 250 * time.Millisecond
	}
	idx := attempt - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(d.cfg.RetryDelays) {
		idx = len(d.cfg.RetryDelays) - 1
	}
	return d.cfg.RetryDelays[idx]
}

func sleepWithContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func isRetryableError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, security.ErrBlockedHost) || errors.Is(err, security.ErrInvalidURL) ||
		errors.Is(err, ErrInvalidChannel) || errors.Is(err, ErrChannelNotFound) || errors.Is(err, ErrOriginChanged) {
		return false
	}
	var dErr *deliveryError
	if errors.As(err, &dErr) {
		return dErr.retryable
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	return false
}

func classifyTestStatus(err error) string {
	if err == nil {
		return TestStatusOK
	}
	if errors.Is(err, security.ErrBlockedHost) || errors.Is(err, security.ErrInvalidURL) {
		return TestStatusBlocked
	}
	var dErr *deliveryError
	if errors.As(err, &dErr) && dErr.testStatus != "" {
		return dErr.testStatus
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TestStatusTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		if netErr.Timeout() {
			return TestStatusTimeout
		}
		return TestStatusUnreachable
	}
	return TestStatusError
}

func classifyHTTPStatusError(channelLabel string, statusCode int) *deliveryError {
	switch {
	case statusCode >= 300 && statusCode < 400:
		return &deliveryError{
			statusCode: statusCode,
			retryable:  false,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("%s returned redirect HTTP %d (redirects are disabled)", channelLabel, statusCode),
		}
	case statusCode == 401 || statusCode == 403:
		return &deliveryError{
			statusCode: statusCode,
			retryable:  false,
			testStatus: TestStatusAuthFailed,
			message:    fmt.Sprintf("%s authentication failed with HTTP %d", channelLabel, statusCode),
		}
	case statusCode == 408 || statusCode == 429:
		return &deliveryError{
			statusCode: statusCode,
			retryable:  true,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("%s returned transient HTTP %d", channelLabel, statusCode),
		}
	case statusCode >= 400 && statusCode < 500:
		return &deliveryError{
			statusCode: statusCode,
			retryable:  false,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("%s rejected request with HTTP %d", channelLabel, statusCode),
		}
	default:
		return &deliveryError{
			statusCode: statusCode,
			retryable:  true,
			testStatus: TestStatusError,
			message:    fmt.Sprintf("%s returned server error HTTP %d", channelLabel, statusCode),
		}
	}
}

func classifyTransportError(prefix string, err error) *deliveryError {
	if errors.Is(err, security.ErrBlockedHost) || errors.Is(err, security.ErrInvalidURL) {
		return &deliveryError{
			retryable:  false,
			testStatus: TestStatusBlocked,
			message:    fmt.Sprintf("%s blocked by SSRF policy: %v", prefix, err),
			cause:      err,
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &deliveryError{
			retryable:  true,
			testStatus: TestStatusTimeout,
			message:    fmt.Sprintf("%s timed out", prefix),
			cause:      err,
		}
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return &deliveryError{
			retryable:  true,
			testStatus: TestStatusTimeout,
			message:    fmt.Sprintf("%s timed out: %v", prefix, err),
			cause:      err,
		}
	}
	return &deliveryError{
		retryable:  !errors.Is(err, context.Canceled),
		testStatus: TestStatusUnreachable,
		message:    fmt.Sprintf("%s: %v", prefix, err),
		cause:      err,
	}
}

func sanitizeDeliveryErrorMessage(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 512 {
		return msg[:512]
	}
	return msg
}
