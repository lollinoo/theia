package postgres

// This file implements PostgreSQL persistence and bounded Argon2id secret caching
// for Milestone 6 native alerting (notification channels, alert rules, silences,
// active alert instances, and alert history).

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
)

var _ domain.MonitoringAlertingRepository = (*MonitoringAlertingRepo)(nil)

const (
	monitoringNotificationChannelSecretCacheMaxEntries = 256
	monitoringAlertRulesBuiltinSyncLockName            = "theia.monitoring_alert_rules.builtin_sync"
	defaultAlertHistoryListLimit                       = 50
	maxAlertHistoryListLimit                           = 500
)

// MonitoringAlertingRepo persists alerting channels, rules, silences, instances,
// and history in PostgreSQL with a bounded singleflight cache for channel secrets.
type MonitoringAlertingRepo struct {
	db      *DB
	keyring *crypto.Keyring
	secrets *notificationChannelSecretCache
}

// NewMonitoringAlertingRepo creates a PostgreSQL-backed MonitoringAlertingRepo.
func NewMonitoringAlertingRepo(db *sql.DB, keyring *crypto.Keyring) *MonitoringAlertingRepo {
	return &MonitoringAlertingRepo{
		db:      wrapDB(db),
		keyring: keyring,
		secrets: newNotificationChannelSecretCache(monitoringNotificationChannelSecretCacheMaxEntries),
	}
}

// --- Notification Channels ---

// ListNotificationChannels returns all notification channels ordered by type, name, and ID.
// It never decrypts encrypted_secret.
func (r *MonitoringAlertingRepo) ListNotificationChannels(ctx context.Context) ([]domain.NotificationChannel, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT c.id, c.name, c.type, c.enabled, c.config_json, c.encrypted_secret,
		       c.created_by, COALESCE(cu.username, ''),
		       c.updated_by, COALESCE(uu.username, ''),
		       c.created_at, c.updated_at
		FROM monitoring_notification_channels c
		LEFT JOIN users cu ON cu.id = c.created_by
		LEFT JOIN users uu ON uu.id = c.updated_by
		ORDER BY c.type ASC, c.name ASC, c.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring notification channels: %w", err)
	}
	defer rows.Close()

	items := make([]domain.NotificationChannel, 0)
	for rows.Next() {
		item, err := scanNotificationChannel(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring notification channel: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring notification channels: %w", err)
	}
	return items, nil
}

// GetNotificationChannelByID fetches a single notification channel by ID without decrypting its secret.
func (r *MonitoringAlertingRepo) GetNotificationChannelByID(ctx context.Context, id string) (*domain.NotificationChannel, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT c.id, c.name, c.type, c.enabled, c.config_json, c.encrypted_secret,
		       c.created_by, COALESCE(cu.username, ''),
		       c.updated_by, COALESCE(uu.username, ''),
		       c.created_at, c.updated_at
		FROM monitoring_notification_channels c
		LEFT JOIN users cu ON cu.id = c.created_by
		LEFT JOIN users uu ON uu.id = c.updated_by
		WHERE c.id = ?
	`, strings.TrimSpace(id))

	item, err := scanNotificationChannel(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotificationChannelNotFound
		}
		return nil, fmt.Errorf("getting monitoring notification channel %s: %w", id, err)
	}
	return &item, nil
}

// GetNotificationChannelsByIDs fetches notification channels matching ids without decrypting secrets.
func (r *MonitoringAlertingRepo) GetNotificationChannelsByIDs(ctx context.Context, ids []string) ([]domain.NotificationChannel, error) {
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return []domain.NotificationChannel{}, nil
	}

	placeholders := make([]string, len(unique))
	args := make([]any, len(unique))
	for i, id := range unique {
		placeholders[i] = "?"
		args[i] = id
	}

	query := fmt.Sprintf(`
		SELECT c.id, c.name, c.type, c.enabled, c.config_json, c.encrypted_secret,
		       c.created_by, COALESCE(cu.username, ''),
		       c.updated_by, COALESCE(uu.username, ''),
		       c.created_at, c.updated_at
		FROM monitoring_notification_channels c
		LEFT JOIN users cu ON cu.id = c.created_by
		LEFT JOIN users uu ON uu.id = c.updated_by
		WHERE c.id IN (%s)
		ORDER BY c.type ASC, c.name ASC, c.id ASC
	`, strings.Join(placeholders, ", "))

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("getting monitoring notification channels by ids: %w", err)
	}
	defer rows.Close()

	items := make([]domain.NotificationChannel, 0, len(unique))
	for rows.Next() {
		item, err := scanNotificationChannel(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring notification channel: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring notification channels: %w", err)
	}
	return items, nil
}

// CreateNotificationChannel validates, encrypts secrets when present, and inserts a new channel.
func (r *MonitoringAlertingRepo) CreateNotificationChannel(ctx context.Context, input domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	ch := input.Channel
	if strings.TrimSpace(ch.ID) == "" {
		ch.ID = uuid.NewString()
	}
	if err := ch.Validate(); err != nil {
		return nil, err
	}

	encryptedSecret, err := r.prepareChannelCreateSecret(ch.Type, ch.Config, input.Secrets, input.ClearSecret)
	if err != nil {
		return nil, err
	}
	ch.EncryptedSecret = encryptedSecret

	configJSON, err := marshalJSONObject(ch.Config)
	if err != nil {
		return nil, fmt.Errorf("marshaling notification channel config: %w", err)
	}

	now := time.Now().UTC()
	createdBy := nullableTrimmedString(ch.CreatedBy)
	updatedBy := nullableTrimmedString(ch.UpdatedBy)
	if !updatedBy.Valid {
		updatedBy = createdBy
	}

	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_notification_channels (
			id, name, type, enabled, config_json, encrypted_secret,
			created_by, updated_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?)
	`,
		ch.ID,
		ch.Name,
		string(ch.Type),
		ch.Enabled,
		configJSON,
		ch.EncryptedSecret,
		createdBy,
		updatedBy,
		now,
		now,
	); err != nil {
		if isMonitoringAlertingConflictViolation(err) {
			return nil, domain.ErrNotificationChannelConflict
		}
		return nil, fmt.Errorf("creating monitoring notification channel: %w", err)
	}

	return r.GetNotificationChannelByID(ctx, ch.ID)
}

// UpdateNotificationChannel atomically updates a notification channel, preserving stored secrets
// when omitted on unchanged channel type and invalidating the secret cache on commit.
func (r *MonitoringAlertingRepo) UpdateNotificationChannel(ctx context.Context, id string, input domain.NotificationChannelWrite) (*domain.NotificationChannel, error) {
	trimmedID := strings.TrimSpace(id)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting update monitoring notification channel transaction: %w", err)
	}
	defer tx.Rollback()

	existing, err := lockNotificationChannelByIDTx(ctx, tx, trimmedID)
	if err != nil {
		return nil, err
	}

	updated := input.Channel
	updated.ID = existing.ID
	updated.CreatedBy = existing.CreatedBy
	updated.CreatedAt = existing.CreatedAt
	if err := updated.Validate(); err != nil {
		return nil, err
	}

	encryptedSecret, err := r.resolveChannelUpdateSecret(existing, updated.Type, updated.Config, input.Secrets, input.ClearSecret)
	if err != nil {
		return nil, err
	}
	updated.EncryptedSecret = encryptedSecret

	configJSON, err := marshalJSONObject(updated.Config)
	if err != nil {
		return nil, fmt.Errorf("marshaling notification channel config: %w", err)
	}

	now := time.Now().UTC()
	updatedBy := nullableTrimmedString(updated.UpdatedBy)

	if _, err := tx.ExecContext(ctx, `
		UPDATE monitoring_notification_channels
		SET name = ?, type = ?, enabled = ?, config_json = ?::jsonb,
		    encrypted_secret = ?, updated_by = ?, updated_at = ?
		WHERE id = ?
	`,
		updated.Name,
		string(updated.Type),
		updated.Enabled,
		configJSON,
		updated.EncryptedSecret,
		updatedBy,
		now,
		updated.ID,
	); err != nil {
		if isMonitoringAlertingConflictViolation(err) {
			return nil, domain.ErrNotificationChannelConflict
		}
		return nil, fmt.Errorf("updating monitoring notification channel %s: %w", updated.ID, err)
	}

	result, err := getNotificationChannelByIDTx(ctx, tx, updated.ID)
	if err != nil {
		return nil, fmt.Errorf("reading updated monitoring notification channel %s: %w", updated.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing update monitoring notification channel: %w", err)
	}

	r.secrets.InvalidateChannel(updated.ID)
	return result, nil
}

// DeleteNotificationChannel removes a notification channel and invalidates its cached secrets.
func (r *MonitoringAlertingRepo) DeleteNotificationChannel(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)
	res, err := r.db.ExecContext(ctx, `DELETE FROM monitoring_notification_channels WHERE id = ?`, trimmedID)
	if err != nil {
		return fmt.Errorf("deleting monitoring notification channel %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking deleted monitoring notification channel rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrNotificationChannelNotFound
	}
	r.secrets.InvalidateChannel(trimmedID)
	return nil
}

// DecryptNotificationChannelSecrets decrypts ch.EncryptedSecret via the bounded singleflight cache.
func (r *MonitoringAlertingRepo) DecryptNotificationChannelSecrets(ctx context.Context, ch *domain.NotificationChannel) (domain.NotificationChannelSecrets, error) {
	if ch == nil {
		return domain.NotificationChannelSecrets{}, errors.New("notification channel is required")
	}
	if strings.TrimSpace(ch.EncryptedSecret) == "" {
		return domain.NotificationChannelSecrets{}, nil
	}
	if r.keyring == nil {
		return domain.NotificationChannelSecrets{}, errors.New("encryption keyring is required to decrypt notification channel secrets")
	}
	if !crypto.IsEnvelope(ch.EncryptedSecret) {
		return domain.NotificationChannelSecrets{}, errors.New("notification channel secret is not a valid encryption envelope")
	}

	return r.secrets.GetOrDecrypt(ctx, ch.ID, ch.EncryptedSecret, func() (domain.NotificationChannelSecrets, error) {
		plaintext, err := r.keyring.DecryptString(ch.EncryptedSecret)
		if err != nil {
			return domain.NotificationChannelSecrets{}, fmt.Errorf("decrypting notification channel %s secret: %w", ch.ID, err)
		}
		var secrets domain.NotificationChannelSecrets
		if err := json.Unmarshal([]byte(plaintext), &secrets); err != nil {
			return domain.NotificationChannelSecrets{}, fmt.Errorf("decoding notification channel %s secret: %w", ch.ID, err)
		}
		return secrets, nil
	})
}

func (r *MonitoringAlertingRepo) prepareChannelCreateSecret(
	chType domain.NotificationChannelType,
	cfg domain.NotificationChannelConfig,
	secrets *domain.NotificationChannelSecrets,
	clearSecret bool,
) (string, error) {
	requiresSecret := channelTypeRequiresSecret(chType)
	if clearSecret {
		if secrets != nil && !secrets.IsEmpty() {
			return "", errors.New("clear_secret cannot be combined with non-empty secrets")
		}
		if requiresSecret {
			return "", fmt.Errorf("secret cannot be cleared for %s notification channels", chType)
		}
		return "", nil
	}
	if secrets == nil || secrets.IsEmpty() {
		if requiresSecret {
			return "", fmt.Errorf("secrets are required for %s notification channels", chType)
		}
		return "", nil
	}
	normalized, err := secrets.NormalizeAndValidate(chType)
	if err != nil {
		return "", err
	}
	if normalized.IsEmpty() {
		return "", fmt.Errorf("secrets payload contains no valid secret fields for %s notification channel", chType)
	}
	return r.encryptNormalizedChannelSecrets(chType, cfg, normalized)
}

func (r *MonitoringAlertingRepo) resolveChannelUpdateSecret(
	existing *domain.NotificationChannel,
	newType domain.NotificationChannelType,
	newCfg domain.NotificationChannelConfig,
	secrets *domain.NotificationChannelSecrets,
	clearSecret bool,
) (string, error) {
	requiresSecret := channelTypeRequiresSecret(newType)
	if clearSecret {
		if secrets != nil && !secrets.IsEmpty() {
			return "", errors.New("clear_secret cannot be combined with non-empty secrets")
		}
		if requiresSecret {
			return "", fmt.Errorf("secret cannot be cleared for %s notification channels", newType)
		}
		return "", nil
	}
	if secrets != nil {
		if !secrets.IsEmpty() {
			// Always normalize and validate against newType before deciding whether
			// incoming secrets are empty so whitespace-only or cross-type payloads
			// cannot silently wipe ciphertext or bypass origin-binding checks.
			normalized, err := secrets.NormalizeAndValidate(newType)
			if err != nil {
				return "", err
			}
			if normalized.IsEmpty() {
				return "", fmt.Errorf("secrets payload contains no valid secret fields for %s notification channel", newType)
			}
			return r.encryptNormalizedChannelSecrets(newType, newCfg, normalized)
		}
	}
	if newType == existing.Type {
		if requiresSecret && strings.TrimSpace(existing.EncryptedSecret) == "" {
			return "", fmt.Errorf("secrets are required for %s notification channels", newType)
		}
		if newType == domain.NotificationChannelTypeEmail &&
			newCfg.SMTPTLSMode == domain.SMTPTLSModeNone &&
			strings.TrimSpace(existing.EncryptedSecret) != "" {
			return "", errors.New("smtp_password is not allowed when smtp_tls_mode is none")
		}
		return existing.EncryptedSecret, nil
	}
	if requiresSecret {
		return "", fmt.Errorf("secrets are required when changing notification channel type to %s", newType)
	}
	// Changing to webhook/email without new secrets clears stale secrets from the previous type.
	return "", nil
}

func (r *MonitoringAlertingRepo) encryptNormalizedChannelSecrets(
	chType domain.NotificationChannelType,
	cfg domain.NotificationChannelConfig,
	normalized domain.NotificationChannelSecrets,
) (string, error) {
	if r.keyring == nil {
		return "", errors.New("encryption keyring is required to store notification channel secrets")
	}
	if err := normalized.ValidateWithConfig(chType, cfg); err != nil {
		return "", err
	}
	if normalized.IsEmpty() {
		return "", nil
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("marshaling notification channel secrets: %w", err)
	}
	encrypted, err := r.keyring.EncryptString(string(payload))
	if err != nil {
		return "", fmt.Errorf("encrypting notification channel secrets: %w", err)
	}
	return encrypted, nil
}

func channelTypeRequiresSecret(chType domain.NotificationChannelType) bool {
	return chType == domain.NotificationChannelTypeTelegram || chType == domain.NotificationChannelTypeSlack
}

// --- Alert Rules ---

// ListAlertRules returns alert rules matching filter, scoped by AllowedPerms when non-nil.
func (r *MonitoringAlertingRepo) ListAlertRules(ctx context.Context, filter domain.AlertRuleListFilter) ([]domain.AlertRule, error) {
	whereClauses := make([]string, 0, 6)
	args := make([]any, 0, 10)

	permClause, permArgs := buildAlertPermissionClause("r.required_permission", filter.AllowedPerms)
	if permClause != "" {
		whereClauses = append(whereClauses, permClause)
		args = append(args, permArgs...)
	}

	if kind := strings.ToLower(strings.TrimSpace(string(filter.Kind))); kind != "" {
		whereClauses = append(whereClauses, "r.kind = ?")
		args = append(args, kind)
	}
	if group := strings.TrimSpace(filter.Group); group != "" {
		whereClauses = append(whereClauses, "r.rule_group = ?")
		args = append(args, group)
	}
	if filter.Enabled != nil {
		whereClauses = append(whereClauses, "r.enabled = ?")
		args = append(args, *filter.Enabled)
	}
	if filter.IsBuiltin != nil {
		whereClauses = append(whereClauses, "r.is_builtin = ?")
		args = append(args, *filter.IsBuiltin)
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + escapeILIKEPattern(search) + "%"
		whereClauses = append(whereClauses, `(r.name ILIKE ? ESCAPE '\' OR r.description ILIKE ? ESCAPE '\' OR r.uid ILIKE ? ESCAPE '\' OR r.rule_group ILIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern)
	}

	query := `
		SELECT r.id, r.uid, r.name, r.description, r.rule_group, r.kind, r.datasource_id,
		       r.query_expr, r.condition_json, r.eval_interval_seconds, r.for_seconds,
		       r.resolve_for_seconds, r.repeat_interval_seconds, r.severity,
		       r.labels_json, r.annotations_json, r.channel_ids_json, r.notify_on_resolve,
		       r.enabled, r.is_builtin, r.builtin_version, r.required_permission,
		       r.last_eval_at, r.last_eval_error,
		       r.created_by, COALESCE(cu.username, ''),
		       r.updated_by, COALESCE(uu.username, ''),
		       r.created_at, r.updated_at
		FROM monitoring_alert_rules r
		LEFT JOIN users cu ON cu.id = r.created_by
		LEFT JOIN users uu ON uu.id = r.updated_by`
	if len(whereClauses) > 0 {
		query += "\n\t\tWHERE " + strings.Join(whereClauses, " AND ")
	}
	query += "\n\t\tORDER BY r.is_builtin DESC, r.rule_group ASC, r.name ASC, r.id ASC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring alert rules: %w", err)
	}
	defer rows.Close()

	items := make([]domain.AlertRule, 0)
	for rows.Next() {
		item, err := scanAlertRule(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring alert rule: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring alert rules: %w", err)
	}
	return items, nil
}

// GetAlertRuleByID fetches one alert rule by primary ID.
func (r *MonitoringAlertingRepo) GetAlertRuleByID(ctx context.Context, id string) (*domain.AlertRule, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT r.id, r.uid, r.name, r.description, r.rule_group, r.kind, r.datasource_id,
		       r.query_expr, r.condition_json, r.eval_interval_seconds, r.for_seconds,
		       r.resolve_for_seconds, r.repeat_interval_seconds, r.severity,
		       r.labels_json, r.annotations_json, r.channel_ids_json, r.notify_on_resolve,
		       r.enabled, r.is_builtin, r.builtin_version, r.required_permission,
		       r.last_eval_at, r.last_eval_error,
		       r.created_by, COALESCE(cu.username, ''),
		       r.updated_by, COALESCE(uu.username, ''),
		       r.created_at, r.updated_at
		FROM monitoring_alert_rules r
		LEFT JOIN users cu ON cu.id = r.created_by
		LEFT JOIN users uu ON uu.id = r.updated_by
		WHERE r.id = ?
	`, strings.TrimSpace(id))

	item, err := scanAlertRule(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAlertRuleNotFound
		}
		return nil, fmt.Errorf("getting monitoring alert rule %s: %w", id, err)
	}
	return &item, nil
}

// GetAlertRuleByUID fetches one alert rule by stable UID.
func (r *MonitoringAlertingRepo) GetAlertRuleByUID(ctx context.Context, uid string) (*domain.AlertRule, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT r.id, r.uid, r.name, r.description, r.rule_group, r.kind, r.datasource_id,
		       r.query_expr, r.condition_json, r.eval_interval_seconds, r.for_seconds,
		       r.resolve_for_seconds, r.repeat_interval_seconds, r.severity,
		       r.labels_json, r.annotations_json, r.channel_ids_json, r.notify_on_resolve,
		       r.enabled, r.is_builtin, r.builtin_version, r.required_permission,
		       r.last_eval_at, r.last_eval_error,
		       r.created_by, COALESCE(cu.username, ''),
		       r.updated_by, COALESCE(uu.username, ''),
		       r.created_at, r.updated_at
		FROM monitoring_alert_rules r
		LEFT JOIN users cu ON cu.id = r.created_by
		LEFT JOIN users uu ON uu.id = r.updated_by
		WHERE r.uid = ?
	`, strings.ToLower(strings.TrimSpace(uid)))

	item, err := scanAlertRule(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAlertRuleNotFound
		}
		return nil, fmt.Errorf("getting monitoring alert rule by uid %s: %w", uid, err)
	}
	return &item, nil
}

// CreateAlertRule validates and inserts a new custom alert rule.
func (r *MonitoringAlertingRepo) CreateAlertRule(ctx context.Context, rule *domain.AlertRule) (*domain.AlertRule, error) {
	if rule == nil {
		return nil, errors.New("alert rule is required")
	}

	item := *rule
	item.IsBuiltin = false
	item.BuiltinVersion = 0
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()
	}
	if strings.TrimSpace(item.UID) == "" {
		item.UID = generateAlertRuleUID(item.Name)
	}
	if err := item.Validate(); err != nil {
		return nil, err
	}

	conditionJSON, err := marshalJSONObject(item.Condition)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule condition: %w", err)
	}
	labelsJSON, err := marshalStringMapJSON(item.Labels)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule labels: %w", err)
	}
	annotationsJSON, err := marshalStringMapJSON(item.Annotations)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule annotations: %w", err)
	}
	channelIDsJSON, err := marshalStringSliceJSON(item.ChannelIDs)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule channel_ids: %w", err)
	}

	now := time.Now().UTC()
	createdBy := nullableTrimmedString(item.CreatedBy)
	updatedBy := nullableTrimmedString(item.UpdatedBy)
	if !updatedBy.Valid {
		updatedBy = createdBy
	}

	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_rules (
			id, uid, name, description, rule_group, kind, datasource_id, query_expr,
			condition_json, eval_interval_seconds, for_seconds, resolve_for_seconds,
			repeat_interval_seconds, severity, labels_json, annotations_json,
			channel_ids_json, notify_on_resolve, enabled, is_builtin, builtin_version,
			required_permission, created_by, updated_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?, ?, FALSE, 0, ?, ?, ?, ?, ?)
	`,
		item.ID,
		item.UID,
		item.Name,
		item.Description,
		item.RuleGroup,
		string(item.Kind),
		nullableTrimmedString(item.DatasourceID),
		item.QueryExpr,
		conditionJSON,
		item.EvalIntervalSeconds,
		item.ForSeconds,
		item.ResolveForSeconds,
		item.RepeatIntervalSeconds,
		string(item.Severity),
		labelsJSON,
		annotationsJSON,
		channelIDsJSON,
		item.NotifyOnResolve,
		item.Enabled,
		item.RequiredPermission,
		createdBy,
		updatedBy,
		now,
		now,
	); err != nil {
		if isMonitoringAlertingConflictViolation(err) {
			return nil, domain.ErrAlertRuleConflict
		}
		if isMonitoringAlertingForeignKeyViolation(err) {
			return nil, domain.ErrAlertReferenceNotFound
		}
		return nil, fmt.Errorf("creating monitoring alert rule: %w", err)
	}

	return r.GetAlertRuleByID(ctx, item.ID)
}

// UpdateAlertRule updates a custom rule in full or updates only the allowed mutable fields
// of a built-in rule after enforcing domain.ValidateBuiltinRuleUpdate.
func (r *MonitoringAlertingRepo) UpdateAlertRule(ctx context.Context, id string, rule *domain.AlertRule) (*domain.AlertRule, error) {
	if rule == nil {
		return nil, errors.New("alert rule is required")
	}

	trimmedID := strings.TrimSpace(id)
	existing, err := r.GetAlertRuleByID(ctx, trimmedID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()

	if existing.IsBuiltin {
		if err := domain.ValidateBuiltinRuleUpdate(*existing, *rule); err != nil {
			return nil, err
		}

		candidate := *existing
		candidate.Enabled = rule.Enabled
		candidate.ChannelIDs = append([]string(nil), rule.ChannelIDs...)
		candidate.ForSeconds = rule.ForSeconds
		candidate.ResolveForSeconds = rule.ResolveForSeconds
		candidate.RepeatIntervalSeconds = rule.RepeatIntervalSeconds
		candidate.Severity = rule.Severity
		candidate.NotifyOnResolve = rule.NotifyOnResolve
		if rule.Annotations != nil {
			candidate.Annotations = make(map[string]string, len(rule.Annotations))
			for k, v := range rule.Annotations {
				candidate.Annotations[k] = v
			}
		} else {
			candidate.Annotations = map[string]string{}
		}
		candidate.Condition.Threshold = cloneFloat64Ptr(rule.Condition.Threshold)
		candidate.Condition.ResolveThreshold = cloneFloat64Ptr(rule.Condition.ResolveThreshold)
		candidate.UpdatedBy = rule.UpdatedBy

		if err := candidate.Validate(); err != nil {
			return nil, err
		}

		conditionJSON, err := marshalJSONObject(candidate.Condition)
		if err != nil {
			return nil, fmt.Errorf("marshaling builtin alert rule condition: %w", err)
		}
		annotationsJSON, err := marshalStringMapJSON(candidate.Annotations)
		if err != nil {
			return nil, fmt.Errorf("marshaling builtin alert rule annotations: %w", err)
		}
		channelIDsJSON, err := marshalStringSliceJSON(candidate.ChannelIDs)
		if err != nil {
			return nil, fmt.Errorf("marshaling builtin alert rule channel_ids: %w", err)
		}

		res, err := r.db.ExecContext(ctx, `
			UPDATE monitoring_alert_rules
			SET enabled = ?, channel_ids_json = ?::jsonb, for_seconds = ?,
			    resolve_for_seconds = ?, repeat_interval_seconds = ?, severity = ?,
			    notify_on_resolve = ?, annotations_json = ?::jsonb, condition_json = ?::jsonb,
			    updated_by = ?, updated_at = ?
			WHERE id = ? AND is_builtin = TRUE
		`,
			candidate.Enabled,
			channelIDsJSON,
			candidate.ForSeconds,
			candidate.ResolveForSeconds,
			candidate.RepeatIntervalSeconds,
			string(candidate.Severity),
			candidate.NotifyOnResolve,
			annotationsJSON,
			conditionJSON,
			nullableTrimmedString(candidate.UpdatedBy),
			now,
			trimmedID,
		)
		if err != nil {
			return nil, fmt.Errorf("updating builtin monitoring alert rule %s: %w", trimmedID, err)
		}
		rowsAffected, err := res.RowsAffected()
		if err != nil {
			return nil, fmt.Errorf("checking updated builtin alert rule rows: %w", err)
		}
		if rowsAffected == 0 {
			return nil, domain.ErrAlertRuleNotFound
		}
		return r.GetAlertRuleByID(ctx, trimmedID)
	}

	candidate := *rule
	candidate.ID = existing.ID
	candidate.IsBuiltin = false
	candidate.BuiltinVersion = 0
	if strings.TrimSpace(candidate.UID) == "" {
		candidate.UID = existing.UID
	}
	if err := candidate.Validate(); err != nil {
		return nil, err
	}

	conditionJSON, err := marshalJSONObject(candidate.Condition)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule condition: %w", err)
	}
	labelsJSON, err := marshalStringMapJSON(candidate.Labels)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule labels: %w", err)
	}
	annotationsJSON, err := marshalStringMapJSON(candidate.Annotations)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule annotations: %w", err)
	}
	channelIDsJSON, err := marshalStringSliceJSON(candidate.ChannelIDs)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert rule channel_ids: %w", err)
	}

	res, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_alert_rules
		SET uid = ?, name = ?, description = ?, rule_group = ?, kind = ?,
		    datasource_id = ?, query_expr = ?, condition_json = ?::jsonb,
		    eval_interval_seconds = ?, for_seconds = ?, resolve_for_seconds = ?,
		    repeat_interval_seconds = ?, severity = ?, labels_json = ?::jsonb,
		    annotations_json = ?::jsonb, channel_ids_json = ?::jsonb,
		    notify_on_resolve = ?, enabled = ?, required_permission = ?,
		    updated_by = ?, updated_at = ?
		WHERE id = ? AND is_builtin = FALSE
	`,
		candidate.UID,
		candidate.Name,
		candidate.Description,
		candidate.RuleGroup,
		string(candidate.Kind),
		nullableTrimmedString(candidate.DatasourceID),
		candidate.QueryExpr,
		conditionJSON,
		candidate.EvalIntervalSeconds,
		candidate.ForSeconds,
		candidate.ResolveForSeconds,
		candidate.RepeatIntervalSeconds,
		string(candidate.Severity),
		labelsJSON,
		annotationsJSON,
		channelIDsJSON,
		candidate.NotifyOnResolve,
		candidate.Enabled,
		candidate.RequiredPermission,
		nullableTrimmedString(candidate.UpdatedBy),
		now,
		trimmedID,
	)
	if err != nil {
		if isMonitoringAlertingConflictViolation(err) {
			return nil, domain.ErrAlertRuleConflict
		}
		if isMonitoringAlertingForeignKeyViolation(err) {
			return nil, domain.ErrAlertReferenceNotFound
		}
		return nil, fmt.Errorf("updating monitoring alert rule %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("checking updated monitoring alert rule rows: %w", err)
	}
	if rowsAffected == 0 {
		return nil, domain.ErrAlertRuleNotFound
	}
	return r.GetAlertRuleByID(ctx, trimmedID)
}

// SetAlertRuleEnabled toggles a rule's enabled flag without altering other fields.
func (r *MonitoringAlertingRepo) SetAlertRuleEnabled(ctx context.Context, id string, enabled bool, updatedBy *string) (*domain.AlertRule, error) {
	trimmedID := strings.TrimSpace(id)
	res, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_alert_rules
		SET enabled = ?, updated_by = ?, updated_at = ?
		WHERE id = ?
	`, enabled, nullableTrimmedString(updatedBy), time.Now().UTC(), trimmedID)
	if err != nil {
		return nil, fmt.Errorf("setting monitoring alert rule %s enabled: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("checking toggled monitoring alert rule rows: %w", err)
	}
	if rowsAffected == 0 {
		return nil, domain.ErrAlertRuleNotFound
	}
	return r.GetAlertRuleByID(ctx, trimmedID)
}

// UpdateAlertRuleEvalStatus records the latest evaluation timestamp and error message for a rule.
func (r *MonitoringAlertingRepo) UpdateAlertRuleEvalStatus(ctx context.Context, ruleID string, evaluatedAt time.Time, evalErr string) error {
	trimmedID := strings.TrimSpace(ruleID)
	if evaluatedAt.IsZero() {
		evaluatedAt = time.Now().UTC()
	}
	res, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_alert_rules
		SET last_eval_at = ?, last_eval_error = ?
		WHERE id = ?
	`, evaluatedAt.UTC(), strings.TrimSpace(evalErr), trimmedID)
	if err != nil {
		return fmt.Errorf("updating monitoring alert rule %s eval status: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking updated alert rule eval status rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrAlertRuleNotFound
	}
	return nil
}

// DeleteAlertRule removes a custom alert rule. Built-in rules return ErrAlertRuleBuiltinProtected.
func (r *MonitoringAlertingRepo) DeleteAlertRule(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)
	var isBuiltin bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT is_builtin FROM monitoring_alert_rules WHERE id = ?
	`, trimmedID).Scan(&isBuiltin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrAlertRuleNotFound
		}
		return fmt.Errorf("checking monitoring alert rule %s before delete: %w", trimmedID, err)
	}
	if isBuiltin {
		return domain.ErrAlertRuleBuiltinProtected
	}

	res, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_alert_rules WHERE id = ? AND is_builtin = FALSE
	`, trimmedID)
	if err != nil {
		return fmt.Errorf("deleting monitoring alert rule %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking deleted monitoring alert rule rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrAlertRuleNotFound
	}
	return nil
}

// SyncBuiltinAlertRules idempotently inserts missing built-in rules and upgrades existing
// built-in rules only when builtin_version strictly increases, never overwriting operator
// enabled, channel_ids_json, or datasource_id settings.
func (r *MonitoringAlertingRepo) SyncBuiltinAlertRules(ctx context.Context, builtins []domain.AlertRule) error {
	validated := make([]domain.AlertRule, 0, len(builtins))
	for i := range builtins {
		b := builtins[i]
		if !b.IsBuiltin {
			return fmt.Errorf("sync builtin alert rule %q: is_builtin must be true", b.UID)
		}
		if err := b.Validate(); err != nil {
			return fmt.Errorf("validating builtin alert rule %q: %w", b.UID, err)
		}
		if b.ID == "" {
			b.ID = b.UID
		}
		validated = append(validated, b)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting builtin alert rule sync transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(?)`, monitoringAlertRulesBuiltinSyncLockKey()); err != nil {
		return fmt.Errorf("acquiring builtin alert rule sync advisory lock: %w", err)
	}

	now := time.Now().UTC()
	for _, b := range validated {
		conditionJSON, err := marshalJSONObject(b.Condition)
		if err != nil {
			return fmt.Errorf("marshaling builtin alert rule %s condition: %w", b.UID, err)
		}
		labelsJSON, err := marshalStringMapJSON(b.Labels)
		if err != nil {
			return fmt.Errorf("marshaling builtin alert rule %s labels: %w", b.UID, err)
		}
		annotationsJSON, err := marshalStringMapJSON(b.Annotations)
		if err != nil {
			return fmt.Errorf("marshaling builtin alert rule %s annotations: %w", b.UID, err)
		}
		channelIDsJSON, err := marshalStringSliceJSON(b.ChannelIDs)
		if err != nil {
			return fmt.Errorf("marshaling builtin alert rule %s channel_ids: %w", b.UID, err)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO monitoring_alert_rules (
				id, uid, name, description, rule_group, kind, datasource_id, query_expr,
				condition_json, eval_interval_seconds, for_seconds, resolve_for_seconds,
				repeat_interval_seconds, severity, labels_json, annotations_json,
				channel_ids_json, notify_on_resolve, enabled, is_builtin, builtin_version,
				required_permission, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?::jsonb, ?, ?, TRUE, ?, ?, ?, ?)
			ON CONFLICT (uid) DO UPDATE SET
				name = EXCLUDED.name,
				description = EXCLUDED.description,
				rule_group = EXCLUDED.rule_group,
				kind = EXCLUDED.kind,
				query_expr = EXCLUDED.query_expr,
				condition_json = EXCLUDED.condition_json,
				eval_interval_seconds = EXCLUDED.eval_interval_seconds,
				for_seconds = EXCLUDED.for_seconds,
				resolve_for_seconds = EXCLUDED.resolve_for_seconds,
				repeat_interval_seconds = EXCLUDED.repeat_interval_seconds,
				severity = EXCLUDED.severity,
				labels_json = EXCLUDED.labels_json,
				annotations_json = EXCLUDED.annotations_json,
				notify_on_resolve = EXCLUDED.notify_on_resolve,
				builtin_version = EXCLUDED.builtin_version,
				required_permission = EXCLUDED.required_permission,
				updated_at = EXCLUDED.updated_at
			WHERE monitoring_alert_rules.is_builtin = TRUE
			  AND monitoring_alert_rules.builtin_version < EXCLUDED.builtin_version
		`,
			b.ID,
			b.UID,
			b.Name,
			b.Description,
			b.RuleGroup,
			string(b.Kind),
			nullableTrimmedString(b.DatasourceID),
			b.QueryExpr,
			conditionJSON,
			b.EvalIntervalSeconds,
			b.ForSeconds,
			b.ResolveForSeconds,
			b.RepeatIntervalSeconds,
			string(b.Severity),
			labelsJSON,
			annotationsJSON,
			channelIDsJSON,
			b.NotifyOnResolve,
			b.Enabled,
			b.BuiltinVersion,
			b.RequiredPermission,
			now,
			now,
		); err != nil {
			return fmt.Errorf("syncing builtin alert rule %s: %w", b.UID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing builtin alert rule sync: %w", err)
	}
	return nil
}

// --- Alert Silences ---

// ListAlertSilences returns silences joined with rule, device, area, and creator display names.
func (r *MonitoringAlertingRepo) ListAlertSilences(ctx context.Context, filter domain.AlertSilenceListFilter) ([]domain.AlertSilence, error) {
	now := time.Now().UTC()
	whereClauses := make([]string, 0, 5)
	args := make([]any, 0, 6)

	if filter.ActiveOnly {
		whereClauses = append(whereClauses, "s.expired_at IS NULL AND s.starts_at <= ? AND s.ends_at > ?")
		args = append(args, now, now)
	} else if !filter.IncludeExpired {
		whereClauses = append(whereClauses, "s.expired_at IS NULL AND s.ends_at > ?")
		args = append(args, now)
	}
	if ruleID := strings.TrimSpace(filter.RuleID); ruleID != "" {
		whereClauses = append(whereClauses, "s.rule_id = ?")
		args = append(args, ruleID)
	}
	if deviceID := strings.TrimSpace(filter.DeviceID); deviceID != "" {
		whereClauses = append(whereClauses, "s.device_id = ?")
		args = append(args, deviceID)
	}
	if areaID := strings.TrimSpace(filter.AreaID); areaID != "" {
		whereClauses = append(whereClauses, "s.area_id = ?")
		args = append(args, areaID)
	}

	query := `
		SELECT s.id, s.comment, s.rule_id, COALESCE(r.name, ''),
		       s.device_id, COALESCE(d.hostname, ''),
		       s.area_id, COALESCE(a.name, ''),
		       s.matchers_json, s.starts_at, s.ends_at, s.expired_at,
		       s.created_by, COALESCE(cu.username, ''),
		       s.created_at, s.updated_at
		FROM monitoring_alert_silences s
		LEFT JOIN monitoring_alert_rules r ON r.id = s.rule_id
		LEFT JOIN devices d ON d.id = s.device_id
		LEFT JOIN areas a ON a.id = s.area_id
		LEFT JOIN users cu ON cu.id = s.created_by`
	if len(whereClauses) > 0 {
		query += "\n\t\tWHERE " + strings.Join(whereClauses, " AND ")
	}
	query += "\n\t\tORDER BY s.ends_at DESC, s.created_at DESC, s.id DESC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring alert silences: %w", err)
	}
	defer rows.Close()

	items := make([]domain.AlertSilence, 0)
	for rows.Next() {
		item, err := scanAlertSilence(rows, now)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring alert silence: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring alert silences: %w", err)
	}
	return items, nil
}

// ListActiveAlertSilences returns all silences active at timestamp at.
func (r *MonitoringAlertingRepo) ListActiveAlertSilences(ctx context.Context, at time.Time) ([]domain.AlertSilence, error) {
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}

	rows, err := r.db.QueryContext(ctx, `
		SELECT s.id, s.comment, s.rule_id, COALESCE(r.name, ''),
		       s.device_id, COALESCE(d.hostname, ''),
		       s.area_id, COALESCE(a.name, ''),
		       s.matchers_json, s.starts_at, s.ends_at, s.expired_at,
		       s.created_by, COALESCE(cu.username, ''),
		       s.created_at, s.updated_at
		FROM monitoring_alert_silences s
		LEFT JOIN monitoring_alert_rules r ON r.id = s.rule_id
		LEFT JOIN devices d ON d.id = s.device_id
		LEFT JOIN areas a ON a.id = s.area_id
		LEFT JOIN users cu ON cu.id = s.created_by
		WHERE s.expired_at IS NULL AND s.starts_at <= ? AND s.ends_at > ?
		ORDER BY s.ends_at ASC, s.id ASC
	`, at, at)
	if err != nil {
		return nil, fmt.Errorf("listing active monitoring alert silences: %w", err)
	}
	defer rows.Close()

	items := make([]domain.AlertSilence, 0)
	for rows.Next() {
		item, err := scanAlertSilence(rows, at)
		if err != nil {
			return nil, fmt.Errorf("scanning active monitoring alert silence: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating active monitoring alert silences: %w", err)
	}
	return items, nil
}

// GetAlertSilenceByID fetches one silence by ID with joined display names.
func (r *MonitoringAlertingRepo) GetAlertSilenceByID(ctx context.Context, id string) (*domain.AlertSilence, error) {
	now := time.Now().UTC()
	row := r.db.QueryRowContext(ctx, `
		SELECT s.id, s.comment, s.rule_id, COALESCE(r.name, ''),
		       s.device_id, COALESCE(d.hostname, ''),
		       s.area_id, COALESCE(a.name, ''),
		       s.matchers_json, s.starts_at, s.ends_at, s.expired_at,
		       s.created_by, COALESCE(cu.username, ''),
		       s.created_at, s.updated_at
		FROM monitoring_alert_silences s
		LEFT JOIN monitoring_alert_rules r ON r.id = s.rule_id
		LEFT JOIN devices d ON d.id = s.device_id
		LEFT JOIN areas a ON a.id = s.area_id
		LEFT JOIN users cu ON cu.id = s.created_by
		WHERE s.id = ?
	`, strings.TrimSpace(id))

	item, err := scanAlertSilence(row, now)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrAlertSilenceNotFound
		}
		return nil, fmt.Errorf("getting monitoring alert silence %s: %w", id, err)
	}
	return &item, nil
}

// CreateAlertSilence validates and inserts a new silence.
func (r *MonitoringAlertingRepo) CreateAlertSilence(ctx context.Context, silence *domain.AlertSilence) (*domain.AlertSilence, error) {
	if silence == nil {
		return nil, errors.New("alert silence is required")
	}

	item := *silence
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()
	}
	if err := item.Validate(); err != nil {
		return nil, err
	}

	matchersJSON, err := marshalAlertMatchersJSON(item.Matchers)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert silence matchers: %w", err)
	}

	now := time.Now().UTC()
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_silences (
			id, comment, rule_id, device_id, area_id, matchers_json,
			starts_at, ends_at, expired_at, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?::jsonb, ?, ?, NULL, ?, ?, ?)
	`,
		item.ID,
		item.Comment,
		nullableTrimmedString(item.RuleID),
		nullableTrimmedString(item.DeviceID),
		nullableTrimmedString(item.AreaID),
		matchersJSON,
		item.StartsAt.UTC(),
		item.EndsAt.UTC(),
		nullableTrimmedString(item.CreatedBy),
		now,
		now,
	); err != nil {
		if isMonitoringAlertingForeignKeyViolation(err) {
			return nil, domain.ErrAlertReferenceNotFound
		}
		return nil, fmt.Errorf("creating monitoring alert silence: %w", err)
	}

	return r.GetAlertSilenceByID(ctx, item.ID)
}

// ExpireAlertSilence sets expired_at if not already expired and returns the updated silence.
func (r *MonitoringAlertingRepo) ExpireAlertSilence(ctx context.Context, id string, expiredAt time.Time) (*domain.AlertSilence, error) {
	trimmedID := strings.TrimSpace(id)
	if expiredAt.IsZero() {
		expiredAt = time.Now().UTC()
	} else {
		expiredAt = expiredAt.UTC()
	}

	res, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_alert_silences
		SET expired_at = COALESCE(expired_at, ?), updated_at = ?
		WHERE id = ?
	`, expiredAt, expiredAt, trimmedID)
	if err != nil {
		return nil, fmt.Errorf("expiring monitoring alert silence %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("checking expired monitoring alert silence rows: %w", err)
	}
	if rowsAffected == 0 {
		return nil, domain.ErrAlertSilenceNotFound
	}
	return r.GetAlertSilenceByID(ctx, trimmedID)
}

// DeleteAlertSilence removes a silence permanently by ID.
func (r *MonitoringAlertingRepo) DeleteAlertSilence(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)
	res, err := r.db.ExecContext(ctx, `DELETE FROM monitoring_alert_silences WHERE id = ?`, trimmedID)
	if err != nil {
		return fmt.Errorf("deleting monitoring alert silence %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking deleted monitoring alert silence rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrAlertSilenceNotFound
	}
	return nil
}

// --- Alert Instances ---

// ListAlertInstances returns live alert instances joined with rule metadata and device hostname.
func (r *MonitoringAlertingRepo) ListAlertInstances(ctx context.Context, filter domain.AlertInstanceListFilter) ([]domain.AlertInstance, error) {
	whereClauses := make([]string, 0, 7)
	args := make([]any, 0, 12)

	permClause, permArgs := buildAlertPermissionClause("r.required_permission", filter.AllowedPerms)
	if permClause != "" {
		whereClauses = append(whereClauses, permClause)
		args = append(args, permArgs...)
	}

	if len(filter.States) > 0 {
		placeholders := make([]string, 0, len(filter.States))
		for _, state := range filter.States {
			s := strings.ToLower(strings.TrimSpace(string(state)))
			if s == "" {
				continue
			}
			placeholders = append(placeholders, "?")
			args = append(args, s)
		}
		if len(placeholders) > 0 {
			whereClauses = append(whereClauses, fmt.Sprintf("i.state IN (%s)", strings.Join(placeholders, ", ")))
		}
	}
	if sev := strings.ToLower(strings.TrimSpace(string(filter.Severity))); sev != "" {
		whereClauses = append(whereClauses, "i.severity = ?")
		args = append(args, sev)
	}
	if ruleID := strings.TrimSpace(filter.RuleID); ruleID != "" {
		whereClauses = append(whereClauses, "i.rule_id = ?")
		args = append(args, ruleID)
	}
	if deviceID := strings.TrimSpace(filter.DeviceID); deviceID != "" {
		whereClauses = append(whereClauses, "i.device_id = ?")
		args = append(args, deviceID)
	}
	if filter.Silenced != nil {
		whereClauses = append(whereClauses, "i.silenced = ?")
		args = append(args, *filter.Silenced)
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + escapeILIKEPattern(search) + "%"
		whereClauses = append(whereClauses, `(r.name ILIKE ? ESCAPE '\' OR r.uid ILIKE ? ESCAPE '\' OR i.summary ILIKE ? ESCAPE '\' OR COALESCE(d.hostname, '') ILIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern)
	}

	query := `
		SELECT i.id, i.rule_id, r.uid, r.name, r.rule_group, r.kind, r.is_builtin,
		       i.fingerprint, i.state, i.severity, i.device_id, COALESCE(d.hostname, ''),
		       i.summary, i.labels_json, i.annotations_json, i.value,
		       i.pending_since, i.firing_since, i.resolved_at,
		       i.last_eval_at, i.silenced, i.last_notified_at, i.updated_at
		FROM monitoring_alert_instances i
		JOIN monitoring_alert_rules r ON r.id = i.rule_id
		LEFT JOIN devices d ON d.id = i.device_id`
	if len(whereClauses) > 0 {
		query += "\n\t\tWHERE " + strings.Join(whereClauses, " AND ")
	}
	query += "\n\t\tORDER BY i.updated_at DESC, i.id DESC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring alert instances: %w", err)
	}
	defer rows.Close()

	items := make([]domain.AlertInstance, 0)
	for rows.Next() {
		item, err := scanAlertInstance(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring alert instance: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring alert instances: %w", err)
	}
	return items, nil
}

// ListAlertInstancesByRule returns all persisted instances for a single rule.
func (r *MonitoringAlertingRepo) ListAlertInstancesByRule(ctx context.Context, ruleID string) ([]domain.AlertInstance, error) {
	return r.ListAlertInstances(ctx, domain.AlertInstanceListFilter{
		RuleID: strings.TrimSpace(ruleID),
	})
}

// UpsertAlertInstance atomically inserts or updates an instance keyed by (rule_id, fingerprint).
func (r *MonitoringAlertingRepo) UpsertAlertInstance(ctx context.Context, instance *domain.AlertInstance) (*domain.AlertInstance, error) {
	if instance == nil {
		return nil, errors.New("alert instance is required")
	}

	item := *instance
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()
	}
	item.RuleID = strings.TrimSpace(item.RuleID)
	item.Fingerprint = strings.TrimSpace(item.Fingerprint)
	if item.RuleID == "" || item.Fingerprint == "" {
		return nil, errors.New("alert instance rule_id and fingerprint are required")
	}

	labelsJSON, err := marshalStringMapJSON(item.Labels)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert instance labels: %w", err)
	}
	annotationsJSON, err := marshalStringMapJSON(item.Annotations)
	if err != nil {
		return nil, fmt.Errorf("marshaling alert instance annotations: %w", err)
	}

	now := time.Now().UTC()
	if item.LastEvalAt.IsZero() {
		item.LastEvalAt = now
	}

	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_instances (
			id, rule_id, fingerprint, state, severity, device_id, summary,
			labels_json, annotations_json, value,
			pending_since, firing_since, resolved_at,
			last_eval_at, silenced, last_notified_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (rule_id, fingerprint) DO UPDATE SET
			state = EXCLUDED.state,
			severity = EXCLUDED.severity,
			device_id = EXCLUDED.device_id,
			summary = EXCLUDED.summary,
			labels_json = EXCLUDED.labels_json,
			annotations_json = EXCLUDED.annotations_json,
			value = EXCLUDED.value,
			pending_since = EXCLUDED.pending_since,
			firing_since = EXCLUDED.firing_since,
			resolved_at = EXCLUDED.resolved_at,
			last_eval_at = EXCLUDED.last_eval_at,
			silenced = EXCLUDED.silenced,
			last_notified_at = EXCLUDED.last_notified_at,
			updated_at = EXCLUDED.updated_at
	`,
		item.ID,
		item.RuleID,
		item.Fingerprint,
		string(item.State),
		string(item.Severity),
		nullableTrimmedString(item.DeviceID),
		item.Summary,
		labelsJSON,
		annotationsJSON,
		nullableFloat64(item.Value),
		nullableTime(item.PendingSince),
		nullableTime(item.FiringSince),
		nullableTime(item.ResolvedAt),
		item.LastEvalAt.UTC(),
		item.Silenced,
		nullableTime(item.LastNotifiedAt),
		now,
	); err != nil {
		return nil, fmt.Errorf("upserting monitoring alert instance (%s, %s): %w", item.RuleID, item.Fingerprint, err)
	}

	row := r.db.QueryRowContext(ctx, `
		SELECT i.id, i.rule_id, r.uid, r.name, r.rule_group, r.kind, r.is_builtin,
		       i.fingerprint, i.state, i.severity, i.device_id, COALESCE(d.hostname, ''),
		       i.summary, i.labels_json, i.annotations_json, i.value,
		       i.pending_since, i.firing_since, i.resolved_at,
		       i.last_eval_at, i.silenced, i.last_notified_at, i.updated_at
		FROM monitoring_alert_instances i
		JOIN monitoring_alert_rules r ON r.id = i.rule_id
		LEFT JOIN devices d ON d.id = i.device_id
		WHERE i.rule_id = ? AND i.fingerprint = ?
	`, item.RuleID, item.Fingerprint)

	persisted, err := scanAlertInstance(row)
	if err != nil {
		return nil, fmt.Errorf("reading upserted monitoring alert instance (%s, %s): %w", item.RuleID, item.Fingerprint, err)
	}
	return &persisted, nil
}

// DeleteAlertInstance removes an alert instance by (rule_id, fingerprint).
func (r *MonitoringAlertingRepo) DeleteAlertInstance(ctx context.Context, ruleID, fingerprint string) error {
	if _, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_alert_instances WHERE rule_id = ? AND fingerprint = ?
	`, strings.TrimSpace(ruleID), strings.TrimSpace(fingerprint)); err != nil {
		return fmt.Errorf("deleting monitoring alert instance (%s, %s): %w", ruleID, fingerprint, err)
	}
	return nil
}

// MarkAlertInstanceNotified updates last_notified_at for a (rule_id, fingerprint) instance.
func (r *MonitoringAlertingRepo) MarkAlertInstanceNotified(ctx context.Context, ruleID, fingerprint string, notifiedAt time.Time) error {
	if notifiedAt.IsZero() {
		notifiedAt = time.Now().UTC()
	} else {
		notifiedAt = notifiedAt.UTC()
	}
	if _, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_alert_instances
		SET last_notified_at = ?, updated_at = ?
		WHERE rule_id = ? AND fingerprint = ?
	`, notifiedAt, notifiedAt, strings.TrimSpace(ruleID), strings.TrimSpace(fingerprint)); err != nil {
		return fmt.Errorf("marking monitoring alert instance (%s, %s) notified: %w", ruleID, fingerprint, err)
	}
	return nil
}

// DeleteStaleResolvedAlertInstances deletes resolved alert instances older than cutoff.
func (r *MonitoringAlertingRepo) DeleteStaleResolvedAlertInstances(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_alert_instances
		WHERE state = 'resolved' AND resolved_at IS NOT NULL AND resolved_at < ?
	`, cutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("deleting stale resolved monitoring alert instances: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("checking deleted stale resolved alert instances count: %w", err)
	}
	return n, nil
}

// --- Alert History ---

// AppendAlertHistory inserts an immutable alert lifecycle or notification delivery event.
func (r *MonitoringAlertingRepo) AppendAlertHistory(ctx context.Context, event *domain.AlertHistoryEvent) error {
	if event == nil {
		return errors.New("alert history event is required")
	}

	item := *event
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = time.Now().UTC()
	}

	labelsJSON, err := marshalStringMapJSON(item.Labels)
	if err != nil {
		return fmt.Errorf("marshaling alert history labels: %w", err)
	}
	detailsJSON, err := marshalAnyMapJSON(item.Details)
	if err != nil {
		return fmt.Errorf("marshaling alert history details: %w", err)
	}

	ruleID := nullableTrimmedString(item.RuleID)
	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_alert_history (
			id, rule_id, rule_uid, rule_name, required_permission, fingerprint, event_type,
			previous_state, state, severity, device_id, summary, value,
			labels_json, details_json, created_at
		) VALUES (
			?, ?, ?, ?,
			COALESCE(NULLIF(?, ''), (SELECT required_permission FROM monitoring_alert_rules WHERE id = ?), ''),
			?, ?, ?, ?, ?, ?, ?, ?, ?::jsonb, ?::jsonb, ?
		)
	`,
		item.ID,
		ruleID,
		item.RuleUID,
		item.RuleName,
		strings.TrimSpace(item.RequiredPermission),
		ruleID,
		strings.TrimSpace(item.Fingerprint),
		string(item.EventType),
		item.PreviousState,
		item.State,
		string(item.Severity),
		nullableTrimmedString(item.DeviceID),
		item.Summary,
		nullableFloat64(item.Value),
		labelsJSON,
		detailsJSON,
		item.CreatedAt.UTC(),
	); err != nil {
		return fmt.Errorf("appending monitoring alert history event: %w", err)
	}
	return nil
}

// ListAlertHistory returns paginated alert history events with RBAC filtering and total count.
func (r *MonitoringAlertingRepo) ListAlertHistory(ctx context.Context, filter domain.AlertHistoryListFilter) (*domain.AlertHistoryPage, error) {
	whereClauses := make([]string, 0, 8)
	args := make([]any, 0, 14)

	permClause, permArgs := buildAlertPermissionClause("COALESCE(NULLIF(h.required_permission, ''), r.required_permission, '')", filter.AllowedPerms)
	if permClause != "" {
		whereClauses = append(whereClauses, permClause)
		args = append(args, permArgs...)
	}

	if ruleID := strings.TrimSpace(filter.RuleID); ruleID != "" {
		whereClauses = append(whereClauses, "h.rule_id = ?")
		args = append(args, ruleID)
	}
	if deviceID := strings.TrimSpace(filter.DeviceID); deviceID != "" {
		whereClauses = append(whereClauses, "h.device_id = ?")
		args = append(args, deviceID)
	}
	if eventType := strings.ToLower(strings.TrimSpace(string(filter.EventType))); eventType != "" {
		whereClauses = append(whereClauses, "h.event_type = ?")
		args = append(args, eventType)
	}
	if sev := strings.ToLower(strings.TrimSpace(string(filter.Severity))); sev != "" {
		whereClauses = append(whereClauses, "h.severity = ?")
		args = append(args, sev)
	}
	if filter.Since != nil && !filter.Since.IsZero() {
		whereClauses = append(whereClauses, "h.created_at >= ?")
		args = append(args, filter.Since.UTC())
	}
	if filter.Until != nil && !filter.Until.IsZero() {
		whereClauses = append(whereClauses, "h.created_at <= ?")
		args = append(args, filter.Until.UTC())
	}
	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + escapeILIKEPattern(search) + "%"
		whereClauses = append(whereClauses, `(h.rule_name ILIKE ? ESCAPE '\' OR h.rule_uid ILIKE ? ESCAPE '\' OR h.summary ILIKE ? ESCAPE '\' OR COALESCE(d.hostname, '') ILIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern, pattern)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = defaultAlertHistoryListLimit
	}
	if limit > maxAlertHistoryListLimit {
		limit = maxAlertHistoryListLimit
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	baseFrom := `
		FROM monitoring_alert_history h
		LEFT JOIN monitoring_alert_rules r ON r.id = h.rule_id
		LEFT JOIN devices d ON d.id = h.device_id`
	whereSQL := ""
	if len(whereClauses) > 0 {
		whereSQL = "\n\t\tWHERE " + strings.Join(whereClauses, " AND ")
	}

	var total int
	if err := r.db.QueryRowContext(ctx, "SELECT COUNT(*)"+baseFrom+whereSQL, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("counting monitoring alert history: %w", err)
	}

	pageArgs := make([]any, 0, len(args)+2)
	pageArgs = append(pageArgs, args...)
	pageArgs = append(pageArgs, limit, offset)

	query := `
		SELECT h.id, h.rule_id, h.rule_uid, h.rule_name,
		       COALESCE(NULLIF(h.required_permission, ''), r.required_permission, ''),
		       h.fingerprint, h.event_type,
		       h.previous_state, h.state, h.severity, h.device_id, COALESCE(d.hostname, ''),
		       h.summary, h.value, h.labels_json, h.details_json, h.created_at` +
		baseFrom + whereSQL + "\n\t\tORDER BY h.created_at DESC, h.id DESC\n\t\tLIMIT ? OFFSET ?"

	rows, err := r.db.QueryContext(ctx, query, pageArgs...)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring alert history: %w", err)
	}
	defer rows.Close()

	items := make([]domain.AlertHistoryEvent, 0, limit)
	for rows.Next() {
		item, err := scanAlertHistoryEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring alert history event: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring alert history: %w", err)
	}

	return &domain.AlertHistoryPage{
		Items:  items,
		Total:  total,
		Limit:  limit,
		Offset: offset,
	}, nil
}

// PruneAlertHistory deletes alert history events older than cutoff.
func (r *MonitoringAlertingRepo) PruneAlertHistory(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_alert_history WHERE created_at < ?
	`, cutoff.UTC())
	if err != nil {
		return 0, fmt.Errorf("pruning monitoring alert history: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("checking pruned monitoring alert history rows: %w", err)
	}
	return n, nil
}

// --- scanning & SQL helpers ---

type monitoringAlertingScanner interface {
	Scan(dest ...any) error
}

func lockNotificationChannelByIDTx(ctx context.Context, tx *Tx, id string) (*domain.NotificationChannel, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, name, type, enabled, config_json, encrypted_secret,
		       created_by, '' AS created_by_username,
		       updated_by, '' AS updated_by_username,
		       created_at, updated_at
		FROM monitoring_notification_channels
		WHERE id = ?
		FOR UPDATE
	`, id)
	item, err := scanNotificationChannel(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotificationChannelNotFound
		}
		return nil, fmt.Errorf("locking monitoring notification channel %s: %w", id, err)
	}
	return &item, nil
}

func getNotificationChannelByIDTx(ctx context.Context, tx *Tx, id string) (*domain.NotificationChannel, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT c.id, c.name, c.type, c.enabled, c.config_json, c.encrypted_secret,
		       c.created_by, COALESCE(cu.username, ''),
		       c.updated_by, COALESCE(uu.username, ''),
		       c.created_at, c.updated_at
		FROM monitoring_notification_channels c
		LEFT JOIN users cu ON cu.id = c.created_by
		LEFT JOIN users uu ON uu.id = c.updated_by
		WHERE c.id = ?
	`, id)
	item, err := scanNotificationChannel(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrNotificationChannelNotFound
		}
		return nil, err
	}
	return &item, nil
}

func scanNotificationChannel(scanner monitoringAlertingScanner) (domain.NotificationChannel, error) {
	var (
		item        domain.NotificationChannel
		typeStr     string
		configRaw   []byte
		createdBy   sql.NullString
		createdUser string
		updatedBy   sql.NullString
		updatedUser string
	)
	err := scanner.Scan(
		&item.ID,
		&item.Name,
		&typeStr,
		&item.Enabled,
		&configRaw,
		&item.EncryptedSecret,
		&createdBy,
		&createdUser,
		&updatedBy,
		&updatedUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.NotificationChannel{}, err
	}

	item.Type = domain.NotificationChannelType(typeStr)
	if len(configRaw) > 0 {
		if err := json.Unmarshal(configRaw, &item.Config); err != nil {
			return domain.NotificationChannel{}, fmt.Errorf("unmarshaling config_json: %w", err)
		}
	}
	if createdBy.Valid {
		v := createdBy.String
		item.CreatedBy = &v
	}
	item.CreatedByUsername = createdUser
	if updatedBy.Valid {
		v := updatedBy.String
		item.UpdatedBy = &v
	}
	item.UpdatedByUsername = updatedUser
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func scanAlertRule(scanner monitoringAlertingScanner) (domain.AlertRule, error) {
	var (
		item           domain.AlertRule
		kindStr        string
		datasourceID   sql.NullString
		conditionRaw   []byte
		severityStr    string
		labelsRaw      []byte
		annotationsRaw []byte
		channelIDsRaw  []byte
		lastEvalAt     sql.NullTime
		createdBy      sql.NullString
		createdUser    string
		updatedBy      sql.NullString
		updatedUser    string
	)
	err := scanner.Scan(
		&item.ID,
		&item.UID,
		&item.Name,
		&item.Description,
		&item.RuleGroup,
		&kindStr,
		&datasourceID,
		&item.QueryExpr,
		&conditionRaw,
		&item.EvalIntervalSeconds,
		&item.ForSeconds,
		&item.ResolveForSeconds,
		&item.RepeatIntervalSeconds,
		&severityStr,
		&labelsRaw,
		&annotationsRaw,
		&channelIDsRaw,
		&item.NotifyOnResolve,
		&item.Enabled,
		&item.IsBuiltin,
		&item.BuiltinVersion,
		&item.RequiredPermission,
		&lastEvalAt,
		&item.LastEvalError,
		&createdBy,
		&createdUser,
		&updatedBy,
		&updatedUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.AlertRule{}, err
	}

	item.Kind = domain.AlertRuleKind(kindStr)
	item.Severity = domain.AlertSeverity(severityStr)
	if datasourceID.Valid {
		v := datasourceID.String
		item.DatasourceID = &v
	}
	if len(conditionRaw) > 0 {
		if err := json.Unmarshal(conditionRaw, &item.Condition); err != nil {
			return domain.AlertRule{}, fmt.Errorf("unmarshaling condition_json: %w", err)
		}
	}
	if len(labelsRaw) > 0 {
		if err := json.Unmarshal(labelsRaw, &item.Labels); err != nil {
			return domain.AlertRule{}, fmt.Errorf("unmarshaling labels_json: %w", err)
		}
	}
	if item.Labels == nil {
		item.Labels = map[string]string{}
	}
	if len(annotationsRaw) > 0 {
		if err := json.Unmarshal(annotationsRaw, &item.Annotations); err != nil {
			return domain.AlertRule{}, fmt.Errorf("unmarshaling annotations_json: %w", err)
		}
	}
	if item.Annotations == nil {
		item.Annotations = map[string]string{}
	}
	if len(channelIDsRaw) > 0 {
		if err := json.Unmarshal(channelIDsRaw, &item.ChannelIDs); err != nil {
			return domain.AlertRule{}, fmt.Errorf("unmarshaling channel_ids_json: %w", err)
		}
	}
	if item.ChannelIDs == nil {
		item.ChannelIDs = []string{}
	}
	if lastEvalAt.Valid {
		t := lastEvalAt.Time.UTC()
		item.LastEvalAt = &t
	}
	if createdBy.Valid {
		v := createdBy.String
		item.CreatedBy = &v
	}
	item.CreatedByUsername = createdUser
	if updatedBy.Valid {
		v := updatedBy.String
		item.UpdatedBy = &v
	}
	item.UpdatedByUsername = updatedUser
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func scanAlertSilence(scanner monitoringAlertingScanner, at time.Time) (domain.AlertSilence, error) {
	var (
		item        domain.AlertSilence
		ruleID      sql.NullString
		deviceID    sql.NullString
		areaID      sql.NullString
		matchersRaw []byte
		expiredAt   sql.NullTime
		createdBy   sql.NullString
		createdUser string
	)
	err := scanner.Scan(
		&item.ID,
		&item.Comment,
		&ruleID,
		&item.RuleName,
		&deviceID,
		&item.DeviceHostname,
		&areaID,
		&item.AreaName,
		&matchersRaw,
		&item.StartsAt,
		&item.EndsAt,
		&expiredAt,
		&createdBy,
		&createdUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.AlertSilence{}, err
	}

	if ruleID.Valid {
		v := ruleID.String
		item.RuleID = &v
	}
	if deviceID.Valid {
		v := deviceID.String
		item.DeviceID = &v
	}
	if areaID.Valid {
		v := areaID.String
		item.AreaID = &v
	}
	if len(matchersRaw) > 0 {
		if err := json.Unmarshal(matchersRaw, &item.Matchers); err != nil {
			return domain.AlertSilence{}, fmt.Errorf("unmarshaling matchers_json: %w", err)
		}
	}
	if item.Matchers == nil {
		item.Matchers = []domain.AlertLabelMatcher{}
	}
	item.StartsAt = item.StartsAt.UTC()
	item.EndsAt = item.EndsAt.UTC()
	if expiredAt.Valid {
		t := expiredAt.Time.UTC()
		item.ExpiredAt = &t
	}
	if createdBy.Valid {
		v := createdBy.String
		item.CreatedBy = &v
	}
	item.CreatedByUsername = createdUser
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	item.Active = item.IsActive(at)
	return item, nil
}

func scanAlertInstance(scanner monitoringAlertingScanner) (domain.AlertInstance, error) {
	var (
		item           domain.AlertInstance
		kindStr        string
		stateStr       string
		severityStr    string
		deviceID       sql.NullString
		labelsRaw      []byte
		annotationsRaw []byte
		value          sql.NullFloat64
		pendingSince   sql.NullTime
		firingSince    sql.NullTime
		resolvedAt     sql.NullTime
		lastNotifiedAt sql.NullTime
	)
	err := scanner.Scan(
		&item.ID,
		&item.RuleID,
		&item.RuleUID,
		&item.RuleName,
		&item.RuleGroup,
		&kindStr,
		&item.IsBuiltin,
		&item.Fingerprint,
		&stateStr,
		&severityStr,
		&deviceID,
		&item.Hostname,
		&item.Summary,
		&labelsRaw,
		&annotationsRaw,
		&value,
		&pendingSince,
		&firingSince,
		&resolvedAt,
		&item.LastEvalAt,
		&item.Silenced,
		&lastNotifiedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.AlertInstance{}, err
	}

	item.Kind = domain.AlertRuleKind(kindStr)
	item.State = domain.AlertInstanceState(stateStr)
	item.Severity = domain.AlertSeverity(severityStr)
	if deviceID.Valid {
		v := deviceID.String
		item.DeviceID = &v
	}
	if len(labelsRaw) > 0 {
		if err := json.Unmarshal(labelsRaw, &item.Labels); err != nil {
			return domain.AlertInstance{}, fmt.Errorf("unmarshaling labels_json: %w", err)
		}
	}
	if item.Labels == nil {
		item.Labels = map[string]string{}
	}
	if len(annotationsRaw) > 0 {
		if err := json.Unmarshal(annotationsRaw, &item.Annotations); err != nil {
			return domain.AlertInstance{}, fmt.Errorf("unmarshaling annotations_json: %w", err)
		}
	}
	if item.Annotations == nil {
		item.Annotations = map[string]string{}
	}
	if desc := item.Annotations["description"]; desc != "" {
		item.Description = desc
	}
	if value.Valid {
		v := value.Float64
		item.Value = &v
	}
	if pendingSince.Valid {
		t := pendingSince.Time.UTC()
		item.PendingSince = &t
	}
	if firingSince.Valid {
		t := firingSince.Time.UTC()
		item.FiringSince = &t
	}
	if resolvedAt.Valid {
		t := resolvedAt.Time.UTC()
		item.ResolvedAt = &t
	}
	item.LastEvalAt = item.LastEvalAt.UTC()
	if lastNotifiedAt.Valid {
		t := lastNotifiedAt.Time.UTC()
		item.LastNotifiedAt = &t
	}
	item.SilenceIDs = []string{}
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func scanAlertHistoryEvent(scanner monitoringAlertingScanner) (domain.AlertHistoryEvent, error) {
	var (
		item         domain.AlertHistoryEvent
		ruleID       sql.NullString
		eventTypeStr string
		severityStr  string
		deviceID     sql.NullString
		value        sql.NullFloat64
		labelsRaw    []byte
		detailsRaw   []byte
	)
	err := scanner.Scan(
		&item.ID,
		&ruleID,
		&item.RuleUID,
		&item.RuleName,
		&item.RequiredPermission,
		&item.Fingerprint,
		&eventTypeStr,
		&item.PreviousState,
		&item.State,
		&severityStr,
		&deviceID,
		&item.Hostname,
		&item.Summary,
		&value,
		&labelsRaw,
		&detailsRaw,
		&item.CreatedAt,
	)
	if err != nil {
		return domain.AlertHistoryEvent{}, err
	}

	if ruleID.Valid {
		v := ruleID.String
		item.RuleID = &v
	}
	item.EventType = domain.AlertHistoryEventType(eventTypeStr)
	item.Severity = domain.AlertSeverity(severityStr)
	if deviceID.Valid {
		v := deviceID.String
		item.DeviceID = &v
	}
	if value.Valid {
		v := value.Float64
		item.Value = &v
	}
	if len(labelsRaw) > 0 {
		if err := json.Unmarshal(labelsRaw, &item.Labels); err != nil {
			return domain.AlertHistoryEvent{}, fmt.Errorf("unmarshaling labels_json: %w", err)
		}
	}
	if item.Labels == nil {
		item.Labels = map[string]string{}
	}
	if len(detailsRaw) > 0 {
		if err := json.Unmarshal(detailsRaw, &item.Details); err != nil {
			return domain.AlertHistoryEvent{}, fmt.Errorf("unmarshaling details_json: %w", err)
		}
	}
	if item.Details == nil {
		item.Details = map[string]any{}
	}
	item.CreatedAt = item.CreatedAt.UTC()
	return item, nil
}

func buildAlertPermissionClause(col string, allowedPerms map[string]bool) (string, []any) {
	if allowedPerms == nil {
		return "", nil
	}
	perms := make([]string, 0, len(allowedPerms))
	for perm, allowed := range allowedPerms {
		if allowed && strings.TrimSpace(perm) != "" {
			perms = append(perms, strings.TrimSpace(perm))
		}
	}
	if len(perms) == 0 {
		return fmt.Sprintf("COALESCE(%s, '') = ''", col), nil
	}
	sort.Strings(perms)
	placeholders := make([]string, len(perms))
	args := make([]any, len(perms))
	for i, p := range perms {
		placeholders[i] = "?"
		args[i] = p
	}
	return fmt.Sprintf("(COALESCE(%s, '') = '' OR %s IN (%s))", col, col, strings.Join(placeholders, ", ")), args
}

func monitoringAlertRulesBuiltinSyncLockKey() int64 {
	sum := sha256.Sum256([]byte(monitoringAlertRulesBuiltinSyncLockName))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

func marshalJSONObject(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	return string(raw), nil
}

func marshalStringMapJSON(m map[string]string) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func marshalAnyMapJSON(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func marshalStringSliceJSON(s []string) (string, error) {
	if len(s) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(s)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func marshalAlertMatchersJSON(matchers []domain.AlertLabelMatcher) (string, error) {
	if len(matchers) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(matchers)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func nullableFloat64(ptr *float64) sql.NullFloat64 {
	if ptr == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *ptr, Valid: true}
}

func nullableTime(ptr *time.Time) sql.NullTime {
	if ptr == nil || ptr.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: ptr.UTC(), Valid: true}
}

func cloneFloat64Ptr(ptr *float64) *float64 {
	if ptr == nil {
		return nil
	}
	v := *ptr
	return &v
}

func generateAlertRuleUID(name string) string {
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	slug := slugifyAlertRuleName(name)
	if slug == "" || strings.HasPrefix(slug, "builtin-") || slug == "builtin" {
		return "rule-" + suffix
	}
	maxPrefixLen := domain.AlertRuleMaxUIDLength - len(suffix) - 1
	if len(slug) > maxPrefixLen {
		slug = strings.TrimRight(slug[:maxPrefixLen], "-_")
	}
	if slug == "" {
		return "rule-" + suffix
	}
	return slug + "-" + suffix
}

func slugifyAlertRuleName(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' {
			if b.Len() > 0 && !lastDash {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func isMonitoringAlertingConflictViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isMonitoringAlertingForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// --- bounded Argon2id SecretCache with per-key singleflight coalescing ---

type channelSecretCacheKey struct {
	channelID        string
	ciphertextSHA256 [32]byte
}

type channelDecryptFlight struct {
	done        chan struct{}
	secrets     domain.NotificationChannelSecrets
	err         error
	invalidated bool
}

type notificationChannelSecretCache struct {
	mu         sync.RWMutex
	maxEntries int
	entries    map[channelSecretCacheKey]domain.NotificationChannelSecrets
	order      []channelSecretCacheKey
	inflight   map[channelSecretCacheKey]*channelDecryptFlight
}

func newNotificationChannelSecretCache(maxEntries int) *notificationChannelSecretCache {
	if maxEntries <= 0 {
		maxEntries = monitoringNotificationChannelSecretCacheMaxEntries
	}
	return &notificationChannelSecretCache{
		maxEntries: maxEntries,
		entries:    make(map[channelSecretCacheKey]domain.NotificationChannelSecrets),
		order:      make([]channelSecretCacheKey, 0, maxEntries),
		inflight:   make(map[channelSecretCacheKey]*channelDecryptFlight),
	}
}

func (c *notificationChannelSecretCache) GetOrDecrypt(
	ctx context.Context,
	channelID string,
	ciphertext string,
	decryptFn func() (domain.NotificationChannelSecrets, error),
) (domain.NotificationChannelSecrets, error) {
	key := channelSecretCacheKey{
		channelID:        channelID,
		ciphertextSHA256: sha256.Sum256([]byte(ciphertext)),
	}

	c.mu.RLock()
	if cached, ok := c.entries[key]; ok {
		c.mu.RUnlock()
		return cached.Clone(), nil
	}
	c.mu.RUnlock()

	c.mu.Lock()
	if cached, ok := c.entries[key]; ok {
		c.mu.Unlock()
		return cached.Clone(), nil
	}
	if flight, ok := c.inflight[key]; ok {
		c.mu.Unlock()
		select {
		case <-flight.done:
			if flight.err != nil {
				return domain.NotificationChannelSecrets{}, flight.err
			}
			return flight.secrets.Clone(), nil
		case <-ctx.Done():
			return domain.NotificationChannelSecrets{}, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return domain.NotificationChannelSecrets{}, err
	}

	flight := &channelDecryptFlight{done: make(chan struct{})}
	c.inflight[key] = flight
	c.mu.Unlock()

	var (
		secrets   domain.NotificationChannelSecrets
		err       error
		completed bool
	)
	defer func() {
		c.mu.Lock()
		if cur, ok := c.inflight[key]; ok && cur == flight {
			delete(c.inflight, key)
		}
		if !completed {
			flight.err = errors.New("monitoring notification channel secret decryption panicked")
		} else {
			flight.secrets = secrets
			flight.err = err
			if err == nil && !flight.invalidated {
				if _, exists := c.entries[key]; !exists {
					if len(c.order) >= c.maxEntries {
						oldest := c.order[0]
						c.order = c.order[1:]
						delete(c.entries, oldest)
					}
					c.order = append(c.order, key)
				}
				c.entries[key] = secrets.Clone()
			}
		}
		close(flight.done)
		c.mu.Unlock()
	}()

	secrets, err = decryptFn()
	completed = true
	if err != nil {
		return domain.NotificationChannelSecrets{}, err
	}
	return secrets.Clone(), nil
}

func (c *notificationChannelSecretCache) InvalidateChannel(channelID string) {
	if c == nil || channelID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	kept := c.order[:0]
	for _, key := range c.order {
		if key.channelID == channelID {
			delete(c.entries, key)
			continue
		}
		kept = append(kept, key)
	}
	c.order = kept

	for key, flight := range c.inflight {
		if key.channelID == channelID {
			flight.invalidated = true
		}
	}
}
