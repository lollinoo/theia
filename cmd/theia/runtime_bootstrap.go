package main

// This file defines runtime bootstrap behavior for Theia server startup.

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/api"
	"github.com/lollinoo/theia/internal/cache"
	"github.com/lollinoo/theia/internal/collector"
	"github.com/lollinoo/theia/internal/config"
	"github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
	"github.com/lollinoo/theia/internal/instance"
	"github.com/lollinoo/theia/internal/logging"
	"github.com/lollinoo/theia/internal/metrics"
	"github.com/lollinoo/theia/internal/metrics/remotewrite"
	alertevaluator "github.com/lollinoo/theia/internal/monitoringalerts/evaluator"
	alertnotifier "github.com/lollinoo/theia/internal/monitoringalerts/notifier"
	alertpresets "github.com/lollinoo/theia/internal/monitoringalerts/presets"
	"github.com/lollinoo/theia/internal/monitoringdashboards/presets"
	"github.com/lollinoo/theia/internal/monitoringquery"
	"github.com/lollinoo/theia/internal/observability"
	"github.com/lollinoo/theia/internal/repository/postgres"
	"github.com/lollinoo/theia/internal/scheduler"
	"github.com/lollinoo/theia/internal/secretinput"
	"github.com/lollinoo/theia/internal/service"
	"github.com/lollinoo/theia/internal/settingscache"
	"github.com/lollinoo/theia/internal/ssh"
	"github.com/lollinoo/theia/internal/state"
	"github.com/lollinoo/theia/internal/syslog"
	"github.com/lollinoo/theia/internal/victorialogs"
	"github.com/lollinoo/theia/internal/worker"
	"github.com/lollinoo/theia/internal/ws"
)

type runtimeConfig = config.Config

type runtimeStopper interface {
	Stop()
}

type runtimeStopFunc func()

func (f runtimeStopFunc) Stop() {
	if f != nil {
		f()
	}
}

type cacheSyslogDeviceLookup struct {
	cache *cache.DeviceLinkCache
}

func (l cacheSyslogDeviceLookup) LookupDeviceByIP(ip string) (syslog.DeviceMatch, bool) {
	if l.cache == nil {
		return syslog.DeviceMatch{}, false
	}
	match, ok := l.cache.LookupDeviceByIP(ip)
	if !ok {
		return syslog.DeviceMatch{}, false
	}
	deviceID := ""
	if match.DeviceID != uuid.Nil {
		deviceID = match.DeviceID.String()
	}
	return syslog.DeviceMatch{
		DeviceID: deviceID,
		Hostname: match.Hostname,
		Vendor:   match.Vendor,
	}, true
}

// alertNotifierBridge adapts notifier.Dispatcher to evaluator.NotificationEnqueuer
// without coupling the evaluator package to notifier.
type alertNotifierBridge struct {
	dispatcher *alertnotifier.Dispatcher
}

func (b alertNotifierBridge) EnqueueAlertNotification(
	rule domain.AlertRule,
	inst domain.AlertInstance,
	eventType string,
	channelIDs []string,
) {
	if b.dispatcher == nil || len(channelIDs) == 0 {
		return
	}
	deviceID := ""
	if inst.DeviceID != nil {
		deviceID = *inst.DeviceID
	}
	ev := alertnotifier.NotificationEvent{
		EventType:   eventType,
		Timestamp:   time.Now().UTC(),
		RuleID:      rule.ID,
		RuleUID:     rule.UID,
		RuleName:    rule.Name,
		RuleGroup:   rule.RuleGroup,
		RuleKind:    string(rule.Kind),
		Fingerprint: inst.Fingerprint,
		Severity:    string(inst.Severity),
		State:       string(inst.State),
		DeviceID:    deviceID,
		Hostname:    inst.Hostname,
		Summary:     inst.Summary,
		Description: inst.Description,
		Value:       inst.Value,
		Labels:      inst.Labels,
		Annotations: inst.Annotations,
	}
	for _, chID := range channelIDs {
		b.dispatcher.Enqueue(alertnotifier.DeliveryJob{
			ChannelID: chID,
			Event:     ev,
		})
	}
}

func recordAlertNotificationDeliveryHistory(
	repo domain.MonitoringAlertHistoryRepository,
	cbCtx context.Context,
	result alertnotifier.DeliveryResult,
) {
	if repo == nil || (cbCtx != nil && cbCtx.Err() != nil) || result.Event.EventType == alertnotifier.EventTypeTest {
		return
	}
	eventType := domain.AlertHistoryEventNotificationFailed
	if result.Status == alertnotifier.DeliveryStatusSent {
		eventType = domain.AlertHistoryEventNotificationSent
	}
	var ruleID *string
	if id := strings.TrimSpace(result.Event.RuleID); id != "" {
		ruleID = &id
	}
	var deviceID *string
	if id := strings.TrimSpace(result.Event.DeviceID); id != "" {
		deviceID = &id
	}
	severity := domain.AlertSeverity(strings.TrimSpace(result.Event.Severity))
	if severity == "" {
		severity = domain.AlertSeverityWarning
	}
	fingerprint := strings.TrimSpace(result.Event.Fingerprint)
	if fingerprint == "" {
		fingerprint = "unknown"
	}
	occurredAt := result.OccurredAt
	if occurredAt.IsZero() {
		occurredAt = time.Now().UTC()
	}
	// Never persist secrets in delivery history details.
	details := map[string]any{
		"channel_id":   result.ChannelID,
		"channel_name": result.ChannelName,
		"channel_type": result.ChannelType,
		"status":       result.Status,
		"status_code":  result.StatusCode,
		"attempts":     result.Attempts,
		"latency_ms":   result.LatencyMS,
	}
	if result.Error != "" {
		details["error"] = result.Error
	}
	historyEvent := domain.AlertHistoryEvent{
		RuleID:      ruleID,
		RuleUID:     result.Event.RuleUID,
		RuleName:    result.Event.RuleName,
		Fingerprint: fingerprint,
		EventType:   eventType,
		State:       result.Event.State,
		Severity:    severity,
		DeviceID:    deviceID,
		Hostname:    result.Event.Hostname,
		Summary:     result.Event.Summary,
		Value:       result.Event.Value,
		Labels:      result.Event.Labels,
		Details:     details,
		CreatedAt:   occurredAt,
	}
	if cbCtx == nil {
		cbCtx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(cbCtx), 5*time.Second)
	defer cancel()
	if err := repo.AppendAlertHistory(writeCtx, &historyEvent); err != nil {
		log.Printf("Warning: failed to record alert notification delivery history: channel_id=%s rule_id=%s error=%v", result.ChannelID, result.Event.RuleID, err)
	}
}

// syslogRuntimePolicy holds the live-reloadable syslog ingestion policy and backend app-log sink toggle.
type syslogRuntimePolicy struct {
	policy atomic.Pointer[syslog.PolicySnapshot]

	sinkMu       sync.Mutex
	sink         logging.Sink
	sinkShutdown bool
}

func newSyslogRuntimePolicy(initial domain.SyslogRuntimeSettings, sink logging.Sink) *syslogRuntimePolicy {
	p := &syslogRuntimePolicy{sink: sink}
	p.Apply(initial)
	return p
}

func (p *syslogRuntimePolicy) Snapshot() syslog.PolicySnapshot {
	if snap := p.policy.Load(); snap != nil {
		return *snap
	}
	return syslog.PolicySnapshot{UnknownIPPolicy: syslog.UnknownIPPolicyDrop}
}

func (p *syslogRuntimePolicy) Apply(settings domain.SyslogRuntimeSettings) {
	policyName := syslog.UnknownIPPolicyDrop
	if normalized, err := domain.NormalizeSyslogUnknownIPPolicy(settings.UnknownIPPolicy); err == nil {
		policyName = normalized
	}
	prefixes, _ := syslog.ParseCIDRList(domain.FormatSyslogAllowedCIDRsCSV(settings.AllowedCIDRs))
	snap := syslog.PolicySnapshot{
		UnknownIPPolicy: policyName,
		AllowedPrefixes: prefixes,
		RateLimitPerIP:  settings.RateLimitPerIP,
		RateBurstPerIP:  settings.RateBurstPerIP,
	}

	p.sinkMu.Lock()
	defer p.sinkMu.Unlock()
	p.policy.Store(&snap)
	if !p.sinkShutdown && settings.AppLogsEnabled && p.sink != nil {
		logging.SetSink(p.sink)
	} else {
		logging.ClearSink()
	}
}

func (p *syslogRuntimePolicy) StopSink() {
	p.sinkMu.Lock()
	defer p.sinkMu.Unlock()
	p.sinkShutdown = true
	logging.ClearSink()
}

func configSyslogRuntimeSettings(cfg *runtimeConfig) domain.SyslogRuntimeSettings {
	settings := domain.DefaultSyslogRuntimeSettings()
	if cfg == nil {
		return settings
	}
	if policy, err := domain.NormalizeSyslogUnknownIPPolicy(cfg.Monitoring.SyslogUnknownIPPolicy); err == nil {
		settings.UnknownIPPolicy = policy
	}
	if cidrs, _, err := domain.ParseSyslogAllowedCIDRsCSV(cfg.Monitoring.SyslogAllowedCIDRs); err == nil {
		settings.AllowedCIDRs = cidrs
	}
	if cfg.Monitoring.SyslogRateLimitPerIP >= 0 && cfg.Monitoring.SyslogRateLimitPerIP <= domain.SyslogMaxRateLimitPerIP {
		settings.RateLimitPerIP = cfg.Monitoring.SyslogRateLimitPerIP
	}
	if cfg.Monitoring.SyslogRateBurstPerIP >= 0 && cfg.Monitoring.SyslogRateBurstPerIP <= domain.SyslogMaxRateBurstPerIP {
		settings.RateBurstPerIP = cfg.Monitoring.SyslogRateBurstPerIP
	}
	settings.AppLogsEnabled = cfg.Monitoring.AppLogsToVictoriaLogs
	return settings
}

func loadInitialSyslogRuntimeSettings(cfg *runtimeConfig, settingsRepo domain.SettingsRepository) domain.SyslogRuntimeSettings {
	settings := configSyslogRuntimeSettings(cfg)
	if settingsRepo == nil {
		return settings
	}
	if raw, err := settingsRepo.Get(domain.SettingMonitoringSyslogUnknownIPPolicy); err == nil && strings.TrimSpace(raw) != "" {
		if policy, err := domain.NormalizeSyslogUnknownIPPolicy(raw); err == nil {
			settings.UnknownIPPolicy = policy
		}
	}
	if raw, err := settingsRepo.Get(domain.SettingMonitoringSyslogAllowedCIDRs); err == nil {
		if cidrs, _, err := domain.ParseSyslogAllowedCIDRsCSV(raw); err == nil {
			settings.AllowedCIDRs = cidrs
		}
	}
	if raw, err := settingsRepo.Get(domain.SettingMonitoringSyslogRateLimitPerIP); err == nil && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed >= 0 && parsed <= domain.SyslogMaxRateLimitPerIP {
			settings.RateLimitPerIP = parsed
		}
	}
	if raw, err := settingsRepo.Get(domain.SettingMonitoringSyslogRateBurstPerIP); err == nil && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && parsed >= 0 && parsed <= domain.SyslogMaxRateBurstPerIP {
			settings.RateBurstPerIP = parsed
		}
	}
	if raw, err := settingsRepo.Get(domain.SettingMonitoringAppLogsEnabled); err == nil && strings.TrimSpace(raw) != "" {
		if parsed, err := strconv.ParseBool(strings.TrimSpace(raw)); err == nil {
			settings.AppLogsEnabled = parsed
		}
	}
	return settings
}

type runtimeChild struct {
	name    string
	stopper runtimeStopper
}

type runtimeChildren []runtimeChild

type runtimeServer interface {
	ListenAndServe() error
	Shutdown(ctx context.Context) error
}

type runtimePipelineStarter interface {
	Start(context.Context) error
}

type runtimeTopologyRecoveryCoordinator interface {
	PrepareRecovery(context.Context) (service.DeviceImportTopologyRecoveryPlan, error)
	ResumeRecovery(context.Context, service.DeviceImportTopologyRecoveryPlan) error
}

func startPipelineWithTopologyRecovery(
	ctx context.Context,
	pipeline runtimePipelineStarter,
	coordinator runtimeTopologyRecoveryCoordinator,
) error {
	recovery, err := coordinator.PrepareRecovery(ctx)
	if err != nil {
		return fmt.Errorf("prepare topology import recovery: %w", err)
	}
	if err := pipeline.Start(ctx); err != nil {
		return fmt.Errorf("start runtime pipeline: %w", err)
	}
	if err := coordinator.ResumeRecovery(ctx, recovery); err != nil {
		log.Printf("Warning: failed to resume topology import runs: %v", err)
	}
	return nil
}

type runtimeWebSocketPipeline interface {
	GetOrBuildOverviewSnapshot() (*ws.SnapshotPayload, uint64)
	GetAlerts() ws.AlertMessagePayload
	GetPrometheusStatus() ws.PrometheusStatusPayload
	SyncOverviewClient(*ws.Client, ws.RuntimeSyncRequest)
	ObserveRuntimeAck(*ws.Client, ws.RuntimeCursor)
}

type runtimeBootstrap struct{}

func newRuntimeWebSocketHandler(hub *ws.Hub, pipeline runtimeWebSocketPipeline, allowedOrigins []string) *ws.Handler {
	return ws.NewHandler(
		hub,
		pipeline.GetOrBuildOverviewSnapshot,
		pipeline.GetAlerts,
		pipeline.GetPrometheusStatus,
		ws.WithAllowedOrigins(allowedOrigins),
		ws.WithRuntimeSync(pipeline.SyncOverviewClient),
		ws.WithRuntimeAck(pipeline.ObserveRuntimeAck),
	)
}

var runtimeChildStopTimeout = 10 * time.Second

var loadRuntimeConfig = func(path string) (*runtimeConfig, error) {
	return config.Load(path)
}

var openPrimaryRuntimeDB = postgres.OpenPrimaryDB

var knownSecretPlaceholders = map[string]struct{}{
	"change-me":        {},
	"changeme":         {},
	"example":          {},
	"example-secret":   {},
	"password":         {},
	"secret":           {},
	"theia":            {},
	"devkey1234567890": {},
}

func validateDatabasePolicy(cfg *runtimeConfig) error {
	if strings.TrimSpace(cfg.DBDSN) == "" {
		return fmt.Errorf(
			"postgres is the required database and needs db_dsn; " +
				"set THEIA_DB_DSN using postgres://<postgres-user>:<postgres-password>@<postgres-host>:5432/<postgres-db>?sslmode=disable or start the standard dev stack with make dev",
		)
	}

	return nil
}

func validateDeploymentSecretPolicy(cfg *runtimeConfig) error {
	deploymentEnv := strings.ToLower(strings.TrimSpace(cfg.DeploymentEnv))
	if deploymentEnv != "production" && deploymentEnv != "staging" {
		return nil
	}

	if cfg.InstanceStatePath != "" {
		keyring, err := cfg.CredentialKeyring()
		if err != nil {
			return fmt.Errorf("managed credential keys: %w", err)
		}
		for _, secret := range keyring.Secrets() {
			if isKnownSecretPlaceholder(secret) {
				return fmt.Errorf("%s deployment rejects example managed credential keys", deploymentEnv)
			}
		}
	} else if err := validateEncryptionKeySecretPolicy(deploymentEnv, cfg.DataDir); err != nil {
		return err
	}

	if isPostgresDSNPasswordPlaceholder(cfg.DBDSN) {
		return fmt.Errorf("%s deployment rejects example THEIA_DB_DSN password values", deploymentEnv)
	}
	if postgresPassword := os.Getenv("POSTGRES_PASSWORD"); isKnownSecretPlaceholder(postgresPassword) {
		return fmt.Errorf("%s deployment rejects example POSTGRES_PASSWORD values", deploymentEnv)
	}
	sessionSecret := strings.TrimSpace(cfg.SessionSecret)
	if sessionSecret == "" {
		return fmt.Errorf("THEIA_SESSION_SECRET is required for %s deployment", deploymentEnv)
	}
	if isKnownSecretPlaceholder(sessionSecret) || len(sessionSecret) < 32 {
		return fmt.Errorf("%s deployment rejects weak THEIA_SESSION_SECRET values", deploymentEnv)
	}
	metricsToken := strings.TrimSpace(cfg.MetricsToken)
	if metricsToken == "" {
		return fmt.Errorf("THEIA_METRICS_TOKEN is required for %s deployment", deploymentEnv)
	}
	if isKnownSecretPlaceholder(metricsToken) || len(metricsToken) < 32 {
		return fmt.Errorf("%s deployment rejects weak THEIA_METRICS_TOKEN values", deploymentEnv)
	}

	return nil
}

func validateEncryptionKeySecretPolicy(deploymentEnv, dataDir string) error {
	activeKeyID, err := secretinput.Read("THEIA_ENCRYPTION_KEY_ID")
	if err != nil {
		return err
	}
	keyList, err := secretinput.Read("THEIA_ENCRYPTION_KEYS")
	if err != nil {
		return err
	}
	activeKeyID, keyList = strings.TrimSpace(activeKeyID), strings.TrimSpace(keyList)
	if activeKeyID != "" || keyList != "" {
		if activeKeyID == "" {
			return fmt.Errorf("THEIA_ENCRYPTION_KEY_ID is required for %s deployment when THEIA_ENCRYPTION_KEYS is set", deploymentEnv)
		}
		if keyList == "" {
			return fmt.Errorf("THEIA_ENCRYPTION_KEYS is required for %s deployment when THEIA_ENCRYPTION_KEY_ID is set", deploymentEnv)
		}
		if _, err := crypto.ParseKeyring(activeKeyID, keyList); err != nil {
			return fmt.Errorf("%s deployment rejects malformed THEIA_ENCRYPTION_KEYS: %w", deploymentEnv, err)
		}
		if encryptionKeyListHasPlaceholderSecret(keyList) {
			return fmt.Errorf("%s deployment rejects example THEIA_ENCRYPTION_KEYS values", deploymentEnv)
		}
		return nil
	}

	encryptionKey, err := secretinput.Read("THEIA_ENCRYPTION_KEY")
	if err != nil {
		return err
	}
	encryptionKey = strings.TrimSpace(encryptionKey)
	if encryptionKey == "" {
		if strings.TrimSpace(dataDir) != "" {
			keyring, err := crypto.LoadOrGenerateKeyring(dataDir)
			if err != nil {
				return err
			}
			for _, secret := range keyring.Secrets() {
				if isKnownSecretPlaceholder(secret) {
					return fmt.Errorf("%s deployment rejects example encryption key values", deploymentEnv)
				}
			}
			return nil
		}
		return fmt.Errorf("THEIA_ENCRYPTION_KEY is required for %s deployment", deploymentEnv)
	}
	if isKnownSecretPlaceholder(encryptionKey) {
		return fmt.Errorf("%s deployment rejects example THEIA_ENCRYPTION_KEY values", deploymentEnv)
	}
	return nil
}

func encryptionKeyListHasPlaceholderSecret(keyList string) bool {
	for _, rawPair := range strings.Split(keyList, ",") {
		_, secret, ok := strings.Cut(rawPair, "=")
		if !ok {
			continue
		}
		if isKnownSecretPlaceholder(secret) {
			return true
		}
	}
	return false
}

func isKnownSecretPlaceholder(value string) bool {
	_, ok := knownSecretPlaceholders[strings.ToLower(strings.TrimSpace(value))]
	return ok
}

func isPostgresDSNPasswordPlaceholder(dsn string) bool {
	for _, password := range postgresDSNPasswords(dsn) {
		if isKnownSecretPlaceholder(password) {
			return true
		}
	}

	return false
}

func postgresDSNPasswords(dsn string) []string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" {
		return nil
	}

	var passwords []string
	parsed, err := url.Parse(dsn)
	if err == nil && parsed.Scheme != "" {
		if parsed.User != nil {
			if password, ok := parsed.User.Password(); ok {
				passwords = append(passwords, password)
			}
		}
		for _, password := range parsed.Query()["password"] {
			passwords = append(passwords, password)
		}
		return passwords
	}

	return append(passwords, postgresKeywordDSNValues(dsn, "password")...)
}

func postgresKeywordDSNValues(dsn, wantKey string) []string {
	var values []string
	for i := 0; i < len(dsn); {
		for i < len(dsn) && isPostgresDSNSpace(dsn[i]) {
			i++
		}
		if i >= len(dsn) {
			return values
		}

		keyStart := i
		for i < len(dsn) && dsn[i] != '=' && !isPostgresDSNSpace(dsn[i]) {
			i++
		}
		key := dsn[keyStart:i]
		for i < len(dsn) && isPostgresDSNSpace(dsn[i]) {
			i++
		}
		if key == "" || i >= len(dsn) || dsn[i] != '=' {
			return values
		}
		i++
		for i < len(dsn) && isPostgresDSNSpace(dsn[i]) {
			i++
		}

		var value strings.Builder
		if i < len(dsn) && dsn[i] == '\'' {
			i++
			for i < len(dsn) {
				if dsn[i] == '\\' && i+1 < len(dsn) {
					i++
					value.WriteByte(dsn[i])
					i++
					continue
				}
				if dsn[i] == '\'' {
					i++
					break
				}
				value.WriteByte(dsn[i])
				i++
			}
		} else {
			for i < len(dsn) && !isPostgresDSNSpace(dsn[i]) {
				if dsn[i] == '\\' && i+1 < len(dsn) {
					i++
					value.WriteByte(dsn[i])
					i++
					continue
				}
				value.WriteByte(dsn[i])
				i++
			}
		}

		if strings.EqualFold(key, wantKey) {
			values = append(values, value.String())
		}
	}

	return values
}

func isPostgresDSNSpace(value byte) bool {
	switch value {
	case ' ', '\t', '\n', '\r':
		return true
	default:
		return false
	}
}

func wrapPostgresConnectError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf(
		"connect to database: %w; set THEIA_DB_DSN using postgres://<postgres-user>:<postgres-password>@<postgres-host>:5432/<postgres-db>?sslmode=disable or start the standard dev stack with make dev",
		err,
	)
}

func wrapPostgresOpenError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf(
		"open database: %w; set THEIA_DB_DSN using postgres://<postgres-user>:<postgres-password>@<postgres-host>:5432/<postgres-db>?sslmode=disable or start the standard dev stack with make dev",
		err,
	)
}

func (b *runtimeBootstrap) Run(configPath string) error {
	cfg, err := loadRuntimeConfig(configPath)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}

	logging.Configure(cfg.LogLevel)
	logging.Infof("Config loaded: listen=%s log_level=%s", cfg.ListenAddr, cfg.LogLevel)

	paths := resolveRuntimePaths(cfg)
	if cfg.InstanceStatePath != "" {
		release, err := instance.AcquireLease(cfg.InstanceStatePath)
		if err != nil {
			return err
		}
		defer release()
		keys, err := cfg.CredentialKeyring()
		if err != nil {
			return err
		}
		if err := (&service.Maintenance{StatePath: cfg.InstanceStatePath, ReleaseTag: os.Getenv("THEIA_RELEASE_TAG")}).RequireVerifiedState(cfg.InstanceID(), keys.ActiveKeyID()); err != nil {
			return err
		}
		for _, dir := range []string{paths.appDataDir, paths.backupDir, paths.instanceBackupDir, filepath.Join(paths.appDataDir, "certificates")} {
			if err := instance.PrivateDirectory(dir); err != nil {
				return err
			}
		}
	}

	if err := validateDeploymentSecretPolicy(cfg); err != nil {
		return err
	}
	if err := validateDatabasePolicy(cfg); err != nil {
		return err
	}
	if err := ensurePrivateDir(paths.backupDir); err != nil {
		return fmt.Errorf("prepare backup directory %s: %w", paths.backupDir, err)
	}
	if err := ensurePrivateDir(paths.appDataDir); err != nil {
		return fmt.Errorf("prepare application data directory %s: %w", paths.appDataDir, err)
	}
	if cfg.InstanceStatePath == "" {
		if err := applyPendingPostgresRestoreWithConfig(paths.appDataDir, cfg.DBDSN, paths.backupDir, paths.knownHostsPath, cfg); err != nil {
			return fmt.Errorf("apply pending PostgreSQL restore: %w", err)
		}
	}
	if _, err := os.Stat(paths.knownHostsPath); err == nil {
		if err := ensureFileMode(paths.knownHostsPath, privateFileMode); err != nil {
			return fmt.Errorf("prepare known_hosts file %s: %w", paths.knownHostsPath, err)
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat known_hosts file %s: %w", paths.knownHostsPath, err)
	}

	db, err := openPrimaryRuntimeDB(cfg.DBDSN)
	if err != nil {
		return wrapPostgresOpenError(err)
	}
	defer db.Close()

	// Streaming leases hold connections until the client finishes. Isolate them
	// from application queries and reserve one slot for unsuccessful lock probes.
	leaseDB, err := postgres.OpenPrimaryDB(cfg.DBDSN)
	if err != nil {
		return fmt.Errorf("opening bulk download lease database: %w", err)
	}
	defer leaseDB.Close()
	configureDownloadLeasePool(leaseDB, cfg)
	leaseDB.SetMaxIdleConns(1)
	leaseDB.SetConnMaxIdleTime(5 * time.Minute)

	if err := postgres.ConfigureDBWithLimits(db, cfg.DBMaxOpenConns, cfg.DBMaxIdleConns); err != nil {
		return fmt.Errorf("configure database pool: %w", err)
	}
	log.Printf("Database dialect: %s", postgres.DialectPostgres)

	if err := db.Ping(); err != nil {
		return wrapPostgresConnectError(err)
	}

	encryptionKeyring, err := cfg.CredentialKeyring()
	if err != nil {
		return fmt.Errorf("security configuration error: %w", err)
	}

	if cfg.InstanceStatePath != "" {
		if err := postgres.RequireCurrentSchema(context.Background(), db); err != nil {
			return err
		}
		if err := service.VerifyInstanceIdentity(context.Background(), db, cfg.InstanceID()); err != nil {
			return err
		}
	} else {
		if err := postgres.RunMigrations(db, encryptionKeyring); err != nil {
			return fmt.Errorf("run database migrations: %w", err)
		}
		log.Println("Database migrations completed")
	}

	authRepo := postgres.NewAuthRepo(db)
	authService, err := service.NewAuthService(service.AuthServiceConfig{
		Users:            authRepo,
		Roles:            authRepo,
		Sessions:         authRepo,
		PasswordResets:   authRepo,
		AuditLogs:        authRepo,
		SessionSecret:    []byte(strings.TrimSpace(cfg.SessionSecret)),
		SessionTTL:       minutesToDuration(cfg.SessionTTLMinutes),
		PasswordResetTTL: minutesToDuration(cfg.PasswordResetTTLMinutes),
	})
	if err != nil {
		return fmt.Errorf("initialize auth service: %w", err)
	}
	if cfg.InstanceStatePath == "" {
		if user, created, err := authService.EnsureBootstrapSuperAdmin(context.Background()); err != nil {
			return fmt.Errorf("ensure bootstrap super admin: %w", err)
		} else if created {
			log.Printf("Bootstrap super admin created username=%q must_change_password=true", user.Username)
		}
	}

	yamlRegistry, envVendors, err := loadBootstrapVendorRegistry()
	if err != nil {
		if envVendors != "" {
			return fmt.Errorf("load vendor registry from %s: %w", envVendors, err)
		}
		return fmt.Errorf("load embedded vendor registry: %w", err)
	}
	if envVendors != "" {
		log.Printf("Vendor YAML loaded: %d vendors from %s", yamlRegistry.VendorCount(), envVendors)
	} else {
		log.Printf("Vendor registry loaded: %d vendors (embedded)", yamlRegistry.VendorCount())
	}

	vendorConfigRepo := postgres.NewVendorConfigRepo(db)
	seedVendorConfigs(yamlRegistry, vendorConfigRepo)

	vendorRegistry, err := loadRegistryFromDB(vendorConfigRepo)
	if err != nil || vendorRegistry == nil {
		if err != nil {
			log.Printf("Warning: failed to load registry from DB, falling back to YAML: %v", err)
		} else {
			log.Printf("Warning: DB vendor registry empty/invalid, falling back to YAML registry")
		}
		vendorRegistry = yamlRegistry
	}
	log.Printf("Vendor registry loaded: %d vendors", vendorRegistry.VendorCount())

	cacheInvalidate := make(chan struct{}, 1)

	deviceRepo := postgres.NewDeviceRepo(db, encryptionKeyring, cacheInvalidate)
	linkRepo := postgres.NewLinkRepo(db, cacheInvalidate)
	topologyObservationRepo := postgres.NewTopologyObservationRepo(db)
	deviceLinkCache := cache.NewDeviceLinkCache(deviceRepo, linkRepo, cacheInvalidate)
	deviceChangeNotify := deviceRepo.SubscribeDeviceChanges(256)
	linkChangeNotify := linkRepo.SubscribeLinkChanges(256)
	positionRepo := postgres.NewPositionRepo(db)
	canvasMapRepo := postgres.NewCanvasMapRepo(db, cacheInvalidate)
	canvasMapPositionRepo := postgres.NewCanvasMapPositionRepo(db)
	settingsRepo := settingscache.New(postgres.NewSettingsRepo(db), 5*time.Second)
	logging.Debugf("runtime effective config %s", runtimeDebugSettingsSummary(cfg, settingsRepo))
	snmpProfileRepo := postgres.NewSNMPProfileRepo(db, encryptionKeyring)
	credentialProfileRepo := postgres.NewCredentialProfileRepo(db)
	areaRepo := postgres.NewAreaRepo(db)
	backupJobRepo := postgres.NewBackupJobRepo(db)
	backupFileRepo := postgres.NewBackupFileRepo(db)
	bulkBackupRunRepo := postgres.NewBulkBackupRunRepo(db)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	discoverFunc := newSNMPDiscoverFunc(settingsRepo, vendorRegistry)
	topologyNotify := make(chan struct{}, 1)
	deviceService := service.NewDeviceService(
		deviceRepo,
		linkRepo,
		settingsRepo,
		discoverFunc,
		topologyNotify,
		service.WithLifecycleContext(ctx),
		service.WithContextDiscovery(newSNMPContextDiscoverFunc(settingsRepo, vendorRegistry)),
		service.WithTopologyObservationStore(topologyObservationRepo),
	)
	deviceImportStore := postgres.NewDeviceImportStore(deviceRepo)
	deviceImportTopologyRunRepo := postgres.NewDeviceImportTopologyRunRepo(db, deviceRepo)
	deviceImportService := service.NewDeviceImportService(
		deviceImportStore,
		deviceService,
		canvasMapRepo,
		snmpProfileRepo,
		authRepo,
	)
	deviceImportService.SetTopologyRunStore(deviceImportTopologyRunRepo)

	sshDialer := &ssh.DefaultDialer{}

	knownHostsStore, err := ssh.NewKnownHostsStore(paths.knownHostsPath)
	if err != nil {
		return fmt.Errorf("initialize SSH known hosts store: %w", err)
	}
	log.Printf("SSH known hosts store: %s", paths.knownHostsPath)

	backupService := service.NewBackupService(
		backupJobRepo, backupFileRepo, credentialProfileRepo, deviceRepo, settingsRepo,
		vendorRegistry, sshDialer, encryptionKeyring, paths.backupDir, knownHostsStore.HostKeyCallback(),
		service.WithBulkBackupRunRepo(bulkBackupRunRepo),
		service.WithSSHHostKeyStore(knownHostsStore),
	)
	configureBackupServiceBulkOperationLimits(backupService, cfg)
	bridgeRepo := postgres.NewBridgeRepo(db)
	bridgeService, err := service.NewBridgeService(service.BridgeServiceConfig{
		BridgeRepo:            bridgeRepo,
		SettingsRepo:          settingsRepo,
		Users:                 authRepo,
		AuditLogs:             authRepo,
		BackupService:         backupService,
		CredentialProfileRepo: credentialProfileRepo,
		SessionSecret:         []byte(strings.TrimSpace(cfg.SessionSecret)),
	})
	if err != nil {
		return fmt.Errorf("initialize bridge service: %w", err)
	}

	var instanceBackupService *service.InstanceBackupService
	var backupScheduler *worker.BackupScheduler
	instanceBackupRepo := postgres.NewInstanceBackupRepo(db)
	if err := ensurePrivateDir(paths.instanceBackupDir); err != nil {
		return fmt.Errorf("prepare instance backup directory %s: %w", paths.instanceBackupDir, err)
	}
	instanceBackupService = service.NewInstanceBackupService(
		db,
		instanceBackupRepo,
		settingsRepo,
		paths.instanceBackupDir,
		paths.backupDir,
		paths.knownHostsPath,
		paths.appDataDir,
		cfg.DBDSN,
		encryptionKeyring,
	)
	configureInstanceBackupArchiveLimits(instanceBackupService, cfg)
	if cfg.InstanceStatePath != "" {
		instanceBackupService.SetManagedState(cfg.InstanceStatePath)
		state, err := (instance.Store{Path: cfg.InstanceStatePath}).Load()
		if err != nil {
			return err
		}
		if state.BackupDestination != nil {
			destination, err := instance.NewS3Destination(*state.BackupDestination)
			if err != nil {
				return err
			}
			instanceBackupService.SetBackupDestination(destination)
		}
	}
	log.Printf("Instance backup directory: %s", paths.instanceBackupDir)
	instanceBackupService.FailStaleRunning()
	backupScheduler = worker.NewBackupScheduler(instanceBackupService, instanceBackupRepo, settingsRepo)

	deviceBackupScheduler := worker.NewDeviceBackupScheduler(backupService, backupJobRepo, settingsRepo)
	backupService.ResumeBulkBackupRuns(ctx)

	prometheusURL := ""
	if value, err := settingsRepo.Get(domain.SettingPrometheusURL); err == nil {
		prometheusURL = strings.TrimSpace(value)
	} else {
		log.Printf("Warning: failed to read Prometheus URL: %v", err)
	}

	var promClient collector.PrometheusEnrichmentClient
	promHTTPClient := &http.Client{Timeout: 4 * time.Second}
	if prometheusURL != "" {
		promClient = metrics.NewPromClient(prometheusURL, promHTTPClient)
	} else {
		log.Println("Prometheus integration disabled: no prometheus_url configured")
	}

	hub := ws.NewHub()
	go hub.Run()

	stateStore := state.NewStore()
	pollingDeviceSource := scheduler.NewSavedMapDeviceSource(deviceLinkCache, canvasMapRepo)
	sched := scheduler.NewScheduler(pollingDeviceSource, settingsRepo)
	wirePollRescheduler(deviceService, sched)
	snmpClientFactory := newCollectorSNMPClientFunc(settingsRepo)
	essentialCollector := collector.NewEssentialCollector(vendorRegistry, snmpClientFactory)
	performanceCollector := collector.NewPerformanceCollector(vendorRegistry, snmpClientFactory)
	operationalCollector := collector.NewOperationalCollector(vendorRegistry, snmpClientFactory)
	staticCollector := collector.NewStaticCollector(vendorRegistry, snmpClientFactory)
	promCollector := collector.NewPrometheusCollector(promClient)
	promCollector.SetClientFactory(func(baseURL string) collector.PrometheusEnrichmentClient {
		return metrics.NewPromClient(baseURL, promHTTPClient)
	})
	pipeline := worker.NewPipelineOrchestrator(
		sched,
		stateStore,
		deviceLinkCache,
		hub,
		essentialCollector,
		performanceCollector,
		operationalCollector,
		staticCollector,
		promCollector,
		deviceService,
		settingsRepo,
		topologyNotify,
		deviceChangeNotify,
		linkChangeNotify,
	)
	deviceImportTopologyCoordinator := service.NewDeviceImportTopologyCoordinator(
		deviceImportTopologyRunRepo,
		func(scheduleCtx context.Context, deviceID uuid.UUID) bool {
			device, getErr := deviceService.GetDevice(scheduleCtx, deviceID)
			if getErr != nil || device == nil {
				log.Printf("Topology import bootstrap device unavailable: device_id=%s error=%v", deviceID, getErr)
				return false
			}
			return sched.ScheduleBootstrap(*device, time.Now().UTC())
		},
		func(reconcileCtx context.Context, runID uuid.UUID) (service.DeviceImportTopologyReconciliation, error) {
			snapshot, getErr := deviceImportTopologyRunRepo.Get(reconcileCtx, runID)
			if getErr != nil {
				return service.DeviceImportTopologyReconciliation{}, getErr
			}
			membership, membershipErr := canvasMapRepo.GetMembership(snapshot.Run.MapID)
			if membershipErr != nil {
				return service.DeviceImportTopologyReconciliation{}, membershipErr
			}
			mapDeviceIDs := make([]uuid.UUID, 0, len(membership.Devices))
			for _, member := range membership.Devices {
				mapDeviceIDs = append(mapDeviceIDs, member.DeviceID)
			}
			importedDeviceIDs := make([]uuid.UUID, 0, len(snapshot.Items))
			for _, item := range snapshot.Items {
				importedDeviceIDs = append(importedDeviceIDs, item.DeviceID)
			}
			reconciled, reconcileErr := deviceService.ReconcileStoredTopologyForImport(
				mapDeviceIDs,
				importedDeviceIDs,
			)
			if reconcileErr != nil {
				return service.DeviceImportTopologyReconciliation{}, reconcileErr
			}
			itemResults := make([]domain.DeviceImportTopologyItemReconciliation, 0, len(importedDeviceIDs))
			for _, deviceID := range importedDeviceIDs {
				deviceResult := reconciled.DeviceResults[deviceID]
				itemResults = append(itemResults, domain.DeviceImportTopologyItemReconciliation{
					DeviceID:            deviceID,
					LinksCreated:        deviceResult.LinksCreated,
					UnresolvedNeighbors: deviceResult.UnresolvedNeighbors,
				})
			}
			return service.DeviceImportTopologyReconciliation{
				Items: itemResults,
				FollowupDeviceIDs: deviceService.TopologyBootstrapFollowupDeviceIDs(
					importedDeviceIDs,
				),
			}, nil
		},
		func(runID, mapID uuid.UUID) {
			hub.Broadcast(ws.NewDeviceImportTopologyRunChangedMessage(runID, mapID))
		},
	)
	deviceImportService.SetTopologyBootstrapLauncher(deviceImportTopologyCoordinator.Launch)
	pipeline.SetDeviceImportTopologyObserver(deviceImportTopologyCoordinator)
	wireRuntimeResetter(deviceService, pipeline)

	dbPools := []observability.DatabasePool{
		{Name: "primary", DB: db},
		{Name: "bulk_download", DB: leaseDB},
	}

	var remoteWriter *remotewrite.Writer
	var selfMetricsPusher *remotewrite.SelfMetricsPusher
	var fleetRollupPusher *worker.FleetRollupPusher
	if cfg.Monitoring.RemoteWriteActive() {
		rwCfg := remotewrite.DefaultConfig(cfg.Monitoring.RemoteWriteEndpoint())
		rwCfg.BatchSize = cfg.Monitoring.RemoteWriteBatchSize
		rwCfg.FlushInterval = time.Duration(cfg.Monitoring.RemoteWriteFlushIntervalMS) * time.Millisecond
		rwCfg.QueueCapacity = cfg.Monitoring.RemoteWriteQueueCapacity
		rwCfg.RequestTimeout = time.Duration(cfg.Monitoring.RemoteWriteTimeoutSeconds) * time.Second
		rwCfg.MaxRetries = cfg.Monitoring.RemoteWriteRetries
		rwCfg.Registry = observability.Default()

		writer, err := remotewrite.NewWriter(rwCfg)
		if err != nil {
			return fmt.Errorf("initialize remote_write writer: %w", err)
		}
		writer.Start()
		remoteWriter = writer

		pipeline.SetMetricsSink(remoteWriter)
		fallbackPolicy := remotewrite.InterfacePolicyOverride{}
		if regex := strings.TrimSpace(cfg.Monitoring.DynamicInterfaceDefaultRegex); regex != "" {
			fallbackPolicy.DynamicInterfaceRegex = &regex
		}
		if cfg.Monitoring.DynamicInterfaceMaxSeries > 0 {
			maxSeries := cfg.Monitoring.DynamicInterfaceMaxSeries
			fallbackPolicy.MaxInterfaceSeries = &maxSeries
		}
		pipeline.SetGlobalInterfacePolicyFallback(fallbackPolicy)

		selfMetricsPusher = remotewrite.NewSelfMetricsPusher(remotewrite.SelfMetricsConfig{
			Sink:     remoteWriter,
			Registry: observability.Default(),
			Pools:    dbPools,
			Interval: time.Duration(cfg.Monitoring.SelfMetricsIntervalSeconds) * time.Second,
			Job:      remotewrite.DefaultSelfMetricsJob,
			Instance: runtimeSelfMetricsInstance(cfg.ListenAddr),
		})
		fleetRollupPusher = worker.NewFleetRollupPusher(worker.FleetRollupConfig{
			Sink:       remoteWriter,
			StateStore: stateStore,
			Topology:   deviceLinkCache,
			AreaRepo:   areaRepo,
		})

		redactedEndpoint := cfg.Monitoring.RemoteWriteEndpoint()
		if parsed, parseErr := url.Parse(redactedEndpoint); parseErr == nil {
			redactedEndpoint = parsed.Redacted()
		}
		log.Printf(
			"Native monitoring remote_write enabled: endpoint=%s batch_size=%d flush_interval_ms=%d queue_capacity=%d self_metrics_interval_s=%d",
			redactedEndpoint,
			cfg.Monitoring.RemoteWriteBatchSize,
			cfg.Monitoring.RemoteWriteFlushIntervalMS,
			cfg.Monitoring.RemoteWriteQueueCapacity,
			cfg.Monitoring.SelfMetricsIntervalSeconds,
		)
	} else {
		log.Println("Native monitoring remote_write disabled: no victoria_metrics_url configured or remote_write_enabled=false")
	}

	var logsWriter *victorialogs.Writer
	var logsClient *victorialogs.Client
	var appLogSink logging.Sink
	var syslogReceiver *syslog.Receiver
	var syslogPolicy *syslogRuntimePolicy
	var monitoringQuerySvc *monitoringquery.Service
	var alertDispatcher *alertnotifier.Dispatcher
	var alertEvaluator *alertevaluator.Evaluator
	var alertHistoryPruner *alertevaluator.HistoryPruner

	stopMonitoringStartup := func() {
		if alertEvaluator != nil {
			alertEvaluator.Stop()
		}
		if alertDispatcher != nil {
			alertDispatcher.Stop()
		}
		if alertHistoryPruner != nil {
			alertHistoryPruner.Stop()
		}
		if monitoringQuerySvc != nil {
			monitoringQuerySvc.Close()
		}
		if syslogReceiver != nil {
			syslogReceiver.Stop()
		}
		if syslogPolicy != nil {
			syslogPolicy.StopSink()
		} else {
			logging.ClearSink()
		}
		if logsWriter != nil {
			logsWriter.Stop()
		}
		if remoteWriter != nil {
			remoteWriter.Stop()
		}
	}

	if cfg.Monitoring.LogsWriterActive() {
		vlWriterCfg := victorialogs.DefaultWriterConfig(cfg.Monitoring.VictoriaLogsInsertEndpoint())
		vlWriterCfg.BatchSize = cfg.Monitoring.LogsBatchSize
		vlWriterCfg.FlushInterval = time.Duration(cfg.Monitoring.LogsFlushIntervalMS) * time.Millisecond
		vlWriterCfg.QueueCapacity = cfg.Monitoring.LogsQueueCapacity
		vlWriterCfg.RequestTimeout = time.Duration(cfg.Monitoring.LogsTimeoutSeconds) * time.Second
		vlWriterCfg.MaxRetries = cfg.Monitoring.LogsRetries
		vlWriterCfg.Registry = observability.Default()

		writer, err := victorialogs.NewWriter(vlWriterCfg)
		if err != nil {
			stopMonitoringStartup()
			return fmt.Errorf("initialize victorialogs writer: %w", err)
		}
		writer.Start()
		logsWriter = writer

		client, err := victorialogs.NewClient(victorialogs.DefaultClientConfig(cfg.Monitoring.VictoriaLogsURL))
		if err != nil {
			stopMonitoringStartup()
			return fmt.Errorf("initialize victorialogs client: %w", err)
		}
		logsClient = client

		hostname, _ := os.Hostname()
		hostname = strings.TrimSpace(hostname)
		if hostname == "" {
			hostname = "theia-backend"
		}
		appLogSink = logging.Sink(func(e logging.Entry) {
			logsWriter.Enqueue([]victorialogs.LogEntry{{
				SourceType: victorialogs.SourceTypeTheiaBackend,
				Vendor:     "theia",
				Hostname:   hostname,
				Severity:   e.LevelName,
				Facility:   "app",
				Topic:      "backend",
				Topics:     "backend",
				AppName:    "theia-backend",
				Protocol:   "app",
				Format:     "app",
				Timestamp:  e.Timestamp,
				Message:    e.Message,
			}})
		})

		redactedLogsEndpoint := cfg.Monitoring.VictoriaLogsInsertEndpoint()
		if parsed, parseErr := url.Parse(redactedLogsEndpoint); parseErr == nil {
			redactedLogsEndpoint = parsed.Redacted()
		}
		log.Printf(
			"Native monitoring VictoriaLogs writer enabled: endpoint=%s batch_size=%d flush_interval_ms=%d queue_capacity=%d",
			redactedLogsEndpoint,
			cfg.Monitoring.LogsBatchSize,
			cfg.Monitoring.LogsFlushIntervalMS,
			cfg.Monitoring.LogsQueueCapacity,
		)
	} else {
		log.Println("Native monitoring VictoriaLogs writer disabled: no victoria_logs_url configured")
	}

	initialSyslogSettings := loadInitialSyslogRuntimeSettings(cfg, settingsRepo)
	syslogPolicy = newSyslogRuntimePolicy(initialSyslogSettings, appLogSink)

	if cfg.Monitoring.SyslogActive() {
		// Warm device IP index so the receiver enriches packets immediately on startup.
		if _, warmErr := deviceLinkCache.GetDevices(); warmErr != nil {
			log.Printf("Warning: failed to warm device cache before syslog startup: %v", warmErr)
		}
		receiver, err := syslog.NewReceiver(syslog.Config{
			UDPAddr:         cfg.Monitoring.SyslogUDPAddr,
			TCPAddr:         cfg.Monitoring.SyslogTCPAddr,
			RecvBufferBytes: cfg.Monitoring.SyslogRecvBufferBytes,
			Workers:         cfg.Monitoring.SyslogWorkers,
			QueueCapacity:   cfg.Monitoring.SyslogQueueCapacity,
			DeviceLookup:    cacheSyslogDeviceLookup{cache: deviceLinkCache},
			PolicyProvider:  syslogPolicy.Snapshot,
			Sink:            logsWriter,
			Registry:        observability.Default(),
		})
		if err != nil {
			stopMonitoringStartup()
			return fmt.Errorf("initialize syslog receiver: %w", err)
		}
		if err := receiver.Start(); err != nil {
			stopMonitoringStartup()
			return fmt.Errorf("start syslog receiver: %w", err)
		}
		syslogReceiver = receiver
		log.Printf(
			"Native monitoring syslog receiver started: udp=%s tcp=%s workers=%d queue_capacity=%d",
			cfg.Monitoring.SyslogUDPAddr,
			cfg.Monitoring.SyslogTCPAddr,
			cfg.Monitoring.SyslogWorkers,
			cfg.Monitoring.SyslogQueueCapacity,
		)
	}

	monitoringDatasourceRepo := postgres.NewMonitoringDatasourceRepo(db, encryptionKeyring)
	if err := monitoringDatasourceRepo.EnsureSystemDatasources(
		ctx,
		cfg.Monitoring.VictoriaMetricsURL,
		cfg.Monitoring.VictoriaLogsURL,
	); err != nil {
		stopMonitoringStartup()
		return fmt.Errorf("ensure system monitoring datasources: %w", err)
	}
	monitoringDashboardRepo := postgres.NewMonitoringDashboardRepo(db)
	if err := presets.EnsureBuiltinDashboards(ctx, monitoringDashboardRepo); err != nil {
		stopMonitoringStartup()
		return fmt.Errorf("ensure builtin monitoring dashboards: %w", err)
	}
	monitoringQuerySvc = monitoringquery.NewService(
		monitoringDatasourceRepo,
		monitoringquery.ServiceConfig{
			BundledVictoriaMetricsURL: cfg.Monitoring.VictoriaMetricsURL,
			BundledVictoriaLogsURL:    cfg.Monitoring.VictoriaLogsURL,
		},
	)

	monitoringAlertRepo := postgres.NewMonitoringAlertingRepo(db, encryptionKeyring)
	if err := alertpresets.EnsureBuiltinAlertRules(ctx, monitoringAlertRepo); err != nil {
		stopMonitoringStartup()
		return fmt.Errorf("ensure builtin alert rules: %w", err)
	}
	alertDispatcher = alertnotifier.NewDispatcher(alertnotifier.Config{
		Store: monitoringAlertRepo,
		OnDeliveryResult: func(cbCtx context.Context, result alertnotifier.DeliveryResult) {
			recordAlertNotificationDeliveryHistory(monitoringAlertRepo, cbCtx, result)
		},
	})
	alertDispatcher.Start()

	alertEvaluator = alertevaluator.NewEvaluator(alertevaluator.EvaluatorConfig{
		Repo:         monitoringAlertRepo,
		QueryService: monitoringQuerySvc,
		DeviceLookup: deviceLinkCache,
		Notifier:     alertNotifierBridge{dispatcher: alertDispatcher},
		PipelineSink: pipeline,
		Broadcaster:  hub,
		EvalInterval: time.Duration(cfg.Monitoring.AlertEvalIntervalSeconds) * time.Second,
	})
	alertHistoryPruner = alertevaluator.NewHistoryPruner(alertevaluator.HistoryPrunerConfig{
		Repo:          monitoringAlertRepo,
		RetentionDays: cfg.Monitoring.AlertHistoryRetentionDays,
	})

	if err := startPipelineWithTopologyRecovery(ctx, pipeline, deviceImportTopologyCoordinator); err != nil {
		stopMonitoringStartup()
		return err
	}
	if selfMetricsPusher != nil {
		selfMetricsPusher.Start(ctx)
	}
	if fleetRollupPusher != nil {
		fleetRollupPusher.Start(ctx)
	}
	if backupScheduler != nil {
		backupScheduler.Start(ctx)
	}
	deviceBackupScheduler.Start(ctx)
	alertEvaluator.Start()
	alertHistoryPruner.Start()

	liveTailStopCh := make(chan struct{})
	var liveTailStopOnce sync.Once
	stopLiveTail := runtimeStopFunc(func() {
		liveTailStopOnce.Do(func() {
			close(liveTailStopCh)
		})
	})

	apiSecurity := api.SecurityConfig{
		AllowedOrigins: cfg.AllowedOrigins,
	}
	wsHandler := newRuntimeWebSocketHandler(hub, pipeline, cfg.AllowedOrigins)
	children := runtimeChildren{
		{name: "device-service", stopper: deviceService},
	}
	if remoteWriter != nil {
		children = append(children, runtimeChild{name: "metrics-remote-write", stopper: remoteWriter})
	}
	if logsWriter != nil {
		children = append(children,
			runtimeChild{name: "logs-writer", stopper: logsWriter},
			runtimeChild{name: "app-log-sink", stopper: runtimeStopFunc(syslogPolicy.StopSink)},
		)
	}
	if syslogReceiver != nil {
		children = append(children, runtimeChild{name: "syslog-receiver", stopper: syslogReceiver})
	}
	children = append(children, runtimeChild{name: "pipeline", stopper: pipeline})
	if selfMetricsPusher != nil {
		children = append(children, runtimeChild{name: "self-metrics-pusher", stopper: selfMetricsPusher})
	}
	if fleetRollupPusher != nil {
		children = append(children, runtimeChild{name: "fleet-rollup-pusher", stopper: fleetRollupPusher})
	}
	if backupScheduler != nil {
		children = append(children, runtimeChild{name: "instance-backup-scheduler", stopper: backupScheduler})
	}
	children = append(children,
		runtimeChild{name: "device-backup-scheduler", stopper: deviceBackupScheduler},
		runtimeChild{name: "monitoring-query-proxy", stopper: runtimeStopFunc(monitoringQuerySvc.Close)},
		runtimeChild{name: "alert-history-pruner", stopper: alertHistoryPruner},
		runtimeChild{name: "alert-dispatcher", stopper: alertDispatcher},
		runtimeChild{name: "alert-evaluator", stopper: alertEvaluator},
		runtimeChild{name: "logs-live-tail", stopper: stopLiveTail},
	)

	var server *http.Server
	var restoreShutdownOnce sync.Once
	restoreRestarter := func() {
		restoreShutdownOnce.Do(func() {
			log.Printf("Restore staged successfully; shutting down so the configured supervisor can restart Theia")
			cancel()
			b.stopRuntime(children)

			shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer shutdownCancel()
			if server != nil {
				if err := server.Shutdown(shutdownCtx); err != nil {
					log.Printf("HTTP server shutdown error after restore staging: %v", err)
				}
			}
		})
	}

	syslogRuntimeInfo := api.SyslogRuntimeInfo{
		VictoriaLogsConfigured: cfg.Monitoring.LogsWriterActive(),
		SyslogEnabled:          syslogReceiver != nil,
		Defaults:               configSyslogRuntimeSettings(cfg),
	}
	if syslogReceiver != nil {
		if addr := syslogReceiver.UDPAddr(); addr != nil {
			syslogRuntimeInfo.UDPListenAddr = addr.String()
		} else {
			syslogRuntimeInfo.UDPListenAddr = cfg.Monitoring.SyslogUDPAddr
		}
		if addr := syslogReceiver.TCPAddr(); addr != nil {
			syslogRuntimeInfo.TCPListenAddr = addr.String()
		} else {
			syslogRuntimeInfo.TCPListenAddr = cfg.Monitoring.SyslogTCPAddr
		}
	}

	routerOpts := []api.RouterOption{
		api.WithSecurity(apiSecurity),
		api.WithAuthService(authService),
		api.WithBridgeService(bridgeService),
		api.WithDeviceImportService(deviceImportService),
		api.WithDeviceImportTopologyCoordinator(deviceImportTopologyCoordinator),
		api.WithAuditLogRepository(authRepo),
		api.WithBulkDownloadLeases(postgres.NewBulkOperationLeaseRepo(leaseDB)),
		api.WithRuntimeEnvironment(cfg.DeploymentEnv),
		api.WithSavedLogQueryRepository(postgres.NewSavedLogQueryRepo(db)),
		api.WithMonitoringDashboardRepository(monitoringDashboardRepo),
		api.WithMonitoringDatasourceRepository(monitoringDatasourceRepo),
		api.WithMonitoringQueryService(monitoringQuerySvc),
		api.WithMonitoringAlerts(api.MonitoringAlertsRouterDeps{
			Repo:           monitoringAlertRepo,
			Evaluator:      alertEvaluator,
			Notifier:       alertDispatcher,
			ExternalAlerts: pipeline.GetExternalAlerts,
			BroadcastEvent: hub.Broadcast,
			DeviceLookup:   deviceLinkCache,
			RetentionDays:  cfg.Monitoring.AlertHistoryRetentionDays,
		}),
		api.WithSyslogSettingsRuntime(syslogRuntimeInfo, syslogPolicy.Apply),
		api.WithShutdownSignal(liveTailStopCh),
	}
	if logsClient != nil {
		routerOpts = append(routerOpts, api.WithMonitoringLogsClient(logsClient))
	}

	router := api.NewRouter(db, deviceService, linkRepo, positionRepo, canvasMapRepo, canvasMapPositionRepo, settingsRepo, snmpProfileRepo, credentialProfileRepo, areaRepo, backupService, vendorRegistry, vendorConfigRepo, pipeline, instanceBackupService, restoreRestarter, cfg.BridgeBinariesDir, pipeline.GetOrBuildOverviewState, wsHandler, routerOpts...)
	metricsHandler := observability.Handler(dbPools...)
	metricsToken := strings.TrimSpace(cfg.MetricsToken)
	var activation *service.ManagedActivation
	if cfg.InstanceStatePath != "" {
		activation = &service.ManagedActivation{Store: instance.Store{Path: cfg.InstanceStatePath}, DB: db}
		if err := activation.Reconcile(context.Background()); err != nil {
			return fmt.Errorf("reconcile managed activation: %w", err)
		}
	}
	httpHandler := api.WithManagedActivation(router, activation, db)
	server = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		Addr:              cfg.ListenAddr,
		Handler:           runtimeHTTPHandler(httpHandler, metricsHandler, metricsToken),
	}

	b.handleShutdown(cancel, server, children)

	log.Printf("Theia starting on %s (environment=%s)", cfg.ListenAddr, cfg.DeploymentEnv)
	if cfg.InstanceStatePath != "" {
		if err := (&service.Maintenance{StatePath: cfg.InstanceStatePath, ReleaseTag: os.Getenv("THEIA_RELEASE_TAG")}).MarkWritesReopened(cfg.InstanceID(), encryptionKeyring.ActiveKeyID()); err != nil {
			return err
		}
	}
	if err := b.serve(server); err != nil {
		return fmt.Errorf("server error: %w", err)
	}
	log.Println("Server stopped")
	return nil
}

func configureInstanceBackupArchiveLimits(instanceBackupService *service.InstanceBackupService, cfg *runtimeConfig) {
	if instanceBackupService == nil || cfg == nil {
		return
	}
	instanceBackupService.SetRestoreArchiveLimits(service.RestoreArchiveLimits{
		MaxCompressedBytes: cfg.RestoreArchiveLimits.MaxCompressedBytes,
		MaxTotalBytes:      cfg.RestoreArchiveLimits.MaxTotalBytes,
		MaxEntryBytes:      cfg.RestoreArchiveLimits.MaxEntryBytes,
		MaxFileEntries:     cfg.RestoreArchiveLimits.MaxFileEntries,
	})
	instanceBackupService.SetBackupArchiveLimits(service.BackupArchiveLimits{
		MaxTotalBytes:  cfg.InstanceBackupArchiveLimits.MaxTotalBytes,
		MaxEntryBytes:  cfg.InstanceBackupArchiveLimits.MaxEntryBytes,
		MaxFileEntries: cfg.InstanceBackupArchiveLimits.MaxFileEntries,
		MaxDuration:    time.Duration(cfg.InstanceBackupArchiveLimits.MaxDurationSeconds) * time.Second,
	})
}

// configureDownloadLeasePool reserves one connection for rejecting excess downloads.
func configureDownloadLeasePool(db *sql.DB, cfg *runtimeConfig) {
	limit := service.DefaultBulkOperationLimits.BulkDownloadMaxConcurrentGlobal
	if cfg.BulkDownloadLimits.MaxConcurrentGlobal > 0 {
		limit = cfg.BulkDownloadLimits.MaxConcurrentGlobal
	}
	db.SetMaxOpenConns(limit + 1)
}

func configureBackupServiceBulkOperationLimits(backupService *service.BackupService, cfg *runtimeConfig) {
	if backupService == nil || cfg == nil {
		return
	}
	backupService.SetBulkOperationLimits(service.BulkOperationLimits{
		BulkDownloadMaxDevices:            cfg.BulkDownloadLimits.MaxDevices,
		BulkDownloadMaxFiles:              cfg.BulkDownloadLimits.MaxFiles,
		BulkDownloadMaxBytes:              cfg.BulkDownloadLimits.MaxBytes,
		BulkDownloadMaxConcurrentPerActor: cfg.BulkDownloadLimits.MaxConcurrentPerActor,
		BulkDownloadMaxConcurrentGlobal:   cfg.BulkDownloadLimits.MaxConcurrentGlobal,
	})
}

func minutesToDuration(minutes int) time.Duration {
	if minutes <= 0 {
		return 0
	}
	return time.Duration(minutes) * time.Minute
}

func runtimeHTTPHandler(router http.Handler, metricsHandler http.Handler, metricsToken string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/metrics" {
			if !authenticateMetricsRequest(w, r, metricsToken) {
				return
			}
			metricsHandler.ServeHTTP(w, r)
			return
		}
		if isPprofPath(r.URL.Path) {
			if !authenticateMetricsRequest(w, r, metricsToken) {
				return
			}
			servePprof(w, r)
			return
		}
		router.ServeHTTP(w, r)
	})
}

func isPprofPath(path string) bool {
	return path == "/debug/pprof" || strings.HasPrefix(path, "/debug/pprof/")
}

func servePprof(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/debug/pprof", "/debug/pprof/":
		pprof.Index(w, r)
	case "/debug/pprof/cmdline":
		pprof.Cmdline(w, r)
	case "/debug/pprof/profile":
		pprof.Profile(w, r)
	case "/debug/pprof/symbol":
		pprof.Symbol(w, r)
	case "/debug/pprof/trace":
		pprof.Trace(w, r)
	default:
		name := strings.TrimPrefix(r.URL.Path, "/debug/pprof/")
		pprof.Handler(name).ServeHTTP(w, r)
	}
}

func authenticateMetricsRequest(w http.ResponseWriter, r *http.Request, expectedToken string) bool {
	expectedToken = strings.TrimSpace(expectedToken)
	if expectedToken == "" {
		return true
	}
	if constantTimeStringEqual(metricsBearerToken(r.Header.Get("Authorization")), expectedToken) {
		return true
	}
	w.Header().Set("WWW-Authenticate", `Bearer realm="theia-metrics"`)
	http.Error(w, "metrics authentication required", http.StatusUnauthorized)
	return false
}

func metricsBearerToken(header string) string {
	header = strings.TrimSpace(header)
	if header == "" {
		return ""
	}
	const prefix = "bearer "
	if !strings.HasPrefix(strings.ToLower(header), prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

func constantTimeStringEqual(got, want string) bool {
	if got == "" || want == "" {
		return false
	}
	gotHash := sha256.Sum256([]byte(got))
	wantHash := sha256.Sum256([]byte(want))
	return subtle.ConstantTimeCompare(gotHash[:], wantHash[:]) == 1
}

func runtimeDebugSettingsSummary(cfg *runtimeConfig, settingsRepo domain.SettingsRepository) string {
	cfgLogLevel := ""
	cfgListen := ""
	if cfg != nil {
		cfgLogLevel = cfg.LogLevel
		cfgListen = cfg.ListenAddr
	}
	prometheusSetting := runtimeDebugSetting(settingsRepo, domain.SettingPrometheusURL)

	parts := []string{
		"log_level=" + debugSettingValue(cfgLogLevel),
		"listen=" + debugSettingValue(cfgListen),
		"polling_interval_seconds=" + runtimeDebugSetting(settingsRepo, domain.SettingPollingInterval),
		"pool_performance=" + runtimeDebugSetting(settingsRepo, domain.SettingSNMPWorkerPoolPerformance),
		"pool_operational=" + runtimeDebugSetting(settingsRepo, domain.SettingSNMPWorkerPoolOperational),
		"pool_static=" + runtimeDebugSetting(settingsRepo, domain.SettingSNMPWorkerPoolStatic),
		"polling_max_workers_per_device=" + runtimeDebugSetting(settingsRepo, domain.SettingPollingMaxWorkersPerDevice),
		"snmp_timeout_seconds=" + runtimeDebugSetting(settingsRepo, domain.SettingSNMPTimeout),
		"snmp_retries=" + runtimeDebugSetting(settingsRepo, domain.SettingSNMPRetries),
		"websocket_coalesce_ms=" + runtimeDebugSetting(settingsRepo, domain.SettingPollingWebSocketCoalesceMS),
		"persistence_batch_ms=" + runtimeDebugSetting(settingsRepo, domain.SettingPollingPersistenceBatchMS),
		"topology_discovery_default_mode=" + runtimeDebugSetting(settingsRepo, domain.SettingTopologyDiscoveryDefaultMode),
		fmt.Sprintf("prometheus_configured=%t", strings.TrimSpace(prometheusSetting) != "" && prometheusSetting != "-"),
		fmt.Sprintf("victoriametrics_configured=%t", cfg != nil && strings.TrimSpace(cfg.Monitoring.VictoriaMetricsURL) != ""),
		fmt.Sprintf("victorialogs_configured=%t", cfg != nil && strings.TrimSpace(cfg.Monitoring.VictoriaLogsURL) != ""),
		fmt.Sprintf("remote_write_enabled=%t", cfg != nil && cfg.Monitoring.RemoteWriteActive()),
		fmt.Sprintf("syslog_enabled=%t", cfg != nil && cfg.Monitoring.SyslogActive()),
		fmt.Sprintf("app_logs_enabled=%t", loadInitialSyslogRuntimeSettings(cfg, settingsRepo).AppLogsEnabled),
	}
	return strings.Join(parts, " ")
}

func runtimeSelfMetricsInstance(listenAddr string) string {
	host, err := os.Hostname()
	host = strings.TrimSpace(host)
	if err != nil || host == "" {
		host = "theia-backend"
	}
	port := "8080"
	if _, p, splitErr := net.SplitHostPort(strings.TrimSpace(listenAddr)); splitErr == nil && p != "" {
		port = p
	}
	return net.JoinHostPort(host, port)
}

func runtimeDebugSetting(settingsRepo domain.SettingsRepository, key string) string {
	if settingsRepo == nil {
		return "-"
	}
	value, err := settingsRepo.Get(key)
	if err != nil {
		return "-"
	}
	if key == domain.SettingPrometheusURL || key == domain.SettingGrafanaURL || key == domain.SettingBridgeSecret {
		if strings.TrimSpace(value) == "" {
			return ""
		}
		return "<set>"
	}
	return debugSettingValue(value)
}

func debugSettingValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "-"
	}
	return value
}

func (b *runtimeBootstrap) handleShutdown(cancel context.CancelFunc, server runtimeServer, children runtimeChildren) {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		sig := <-sigCh
		log.Printf("Received signal %s, shutting down...", sig)

		cancel()
		b.stopRuntime(children)

		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			log.Printf("HTTP server shutdown error: %v", err)
		}
	}()
}

func (b *runtimeBootstrap) stopRuntime(children runtimeChildren) {
	for i := len(children) - 1; i >= 0; i-- {
		if children[i].stopper != nil {
			b.stopRuntimeChild(children[i], runtimeChildStopTimeout)
		}
	}
}

func (b *runtimeBootstrap) stopRuntimeChild(child runtimeChild, timeout time.Duration) {
	name := strings.TrimSpace(child.name)
	if name == "" {
		name = fmt.Sprintf("%T", child.stopper)
	}

	startedAt := time.Now()
	done := make(chan struct{})
	go func() {
		defer close(done)
		child.stopper.Stop()
	}()

	if timeout <= 0 {
		<-done
		log.Printf("Runtime child stopped name=%s duration=%s", name, time.Since(startedAt))
		return
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-done:
		log.Printf("Runtime child stopped name=%s duration=%s", name, time.Since(startedAt))
	case <-timer.C:
		log.Printf("Runtime child stop timed out name=%s timeout=%s", name, timeout)
	}
}

func (b *runtimeBootstrap) serve(server runtimeServer) error {
	err := server.ListenAndServe()
	if err == nil || errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
