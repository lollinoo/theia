package postgres

// This file implements PostgreSQL persistence and bounded Argon2id secret caching
// for the Milestone 3 Multi-Datasource registry.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/crypto"
	"github.com/lollinoo/theia/internal/domain"
)

var _ domain.MonitoringDatasourceRepository = (*MonitoringDatasourceRepo)(nil)

const monitoringDatasourceSecretCacheMaxEntries = 256

// MonitoringDatasourceRepo persists monitoring datasources in PostgreSQL and caches
// decrypted credentials in memory to avoid per-query Argon2id overhead.
type MonitoringDatasourceRepo struct {
	db      *DB
	keyring *crypto.Keyring
	secrets *datasourceSecretCache
}

// NewMonitoringDatasourceRepo creates a PostgreSQL-backed MonitoringDatasourceRepo.
func NewMonitoringDatasourceRepo(db *sql.DB, keyring *crypto.Keyring) *MonitoringDatasourceRepo {
	return &MonitoringDatasourceRepo{
		db:      wrapDB(db),
		keyring: keyring,
		secrets: newDatasourceSecretCache(monitoringDatasourceSecretCacheMaxEntries),
	}
}

// List returns monitoring datasources ordered deterministically by kind, default, system, and name.
// It never decrypts encrypted_secret.
func (r *MonitoringDatasourceRepo) List(ctx context.Context, kind domain.DatasourceKind) ([]domain.MonitoringDatasource, error) {
	normalizedKind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(kind))))
	var (
		rows *sql.Rows
		err  error
	)
	if normalizedKind != "" {
		if normalizedKind != domain.DatasourceKindMetrics && normalizedKind != domain.DatasourceKindLogs {
			return nil, fmt.Errorf("unsupported datasource kind %q", kind)
		}
		rows, err = r.db.QueryContext(ctx, `
			SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
			       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
			       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
			       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
			FROM monitoring_datasources d
			LEFT JOIN users u ON u.id = d.created_by
			WHERE d.kind = ?
			ORDER BY d.kind ASC, d.is_default DESC, d.is_system DESC, d.name ASC
		`, string(normalizedKind))
	} else {
		rows, err = r.db.QueryContext(ctx, `
			SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
			       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
			       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
			       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
			FROM monitoring_datasources d
			LEFT JOIN users u ON u.id = d.created_by
			ORDER BY d.kind ASC, d.is_default DESC, d.is_system DESC, d.name ASC
		`)
	}
	if err != nil {
		return nil, fmt.Errorf("listing monitoring datasources: %w", err)
	}
	defer rows.Close()

	items := make([]domain.MonitoringDatasource, 0)
	for rows.Next() {
		item, err := scanMonitoringDatasource(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning monitoring datasource: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring datasources: %w", err)
	}
	return items, nil
}

// GetByID fetches one monitoring datasource by ID without decrypting its secret.
func (r *MonitoringDatasourceRepo) GetByID(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
		       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
		       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
		       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
		FROM monitoring_datasources d
		LEFT JOIN users u ON u.id = d.created_by
		WHERE d.id = ?
	`, strings.TrimSpace(id))

	item, err := scanMonitoringDatasource(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDatasourceNotFound
		}
		return nil, fmt.Errorf("getting monitoring datasource %s: %w", id, err)
	}
	return &item, nil
}

// GetByUID fetches one monitoring datasource by UID without decrypting its secret.
func (r *MonitoringDatasourceRepo) GetByUID(ctx context.Context, uid string) (*domain.MonitoringDatasource, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
		       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
		       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
		       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
		FROM monitoring_datasources d
		LEFT JOIN users u ON u.id = d.created_by
		WHERE d.uid = ?
	`, strings.ToLower(strings.TrimSpace(uid)))

	item, err := scanMonitoringDatasource(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDatasourceNotFound
		}
		return nil, fmt.Errorf("getting monitoring datasource by uid %s: %w", uid, err)
	}
	return &item, nil
}

// GetDefaultByKind returns the active default datasource for kind without decrypting its secret.
func (r *MonitoringDatasourceRepo) GetDefaultByKind(ctx context.Context, kind domain.DatasourceKind) (*domain.MonitoringDatasource, error) {
	normalizedKind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(kind))))
	if normalizedKind != domain.DatasourceKindMetrics && normalizedKind != domain.DatasourceKindLogs {
		return nil, fmt.Errorf("unsupported datasource kind %q", kind)
	}

	row := r.db.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
		       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
		       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
		       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
		FROM monitoring_datasources d
		LEFT JOIN users u ON u.id = d.created_by
		WHERE d.kind = ? AND d.is_default = TRUE
		LIMIT 1
	`, string(normalizedKind))

	item, err := scanMonitoringDatasource(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDatasourceNotFound
		}
		return nil, fmt.Errorf("getting default monitoring datasource for %s: %w", normalizedKind, err)
	}
	return &item, nil
}

// EnsureSystemDatasources upserts the bundled VictoriaMetrics and VictoriaLogs system rows.
// It updates their runtime URLs, preserves any existing admin-selected default per kind,
// and ensures a default exists for each kind.
func (r *MonitoringDatasourceRepo) EnsureSystemDatasources(ctx context.Context, vmURL, vlURL string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting ensure system datasources transaction: %w", err)
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	bundled := []struct {
		uid    string
		name   string
		kind   domain.DatasourceKind
		dsType domain.DatasourceType
		url    string
	}{
		{
			uid:    domain.SystemDatasourceUIDVictoriaMetrics,
			name:   domain.SystemDatasourceNameVictoriaMetrics,
			kind:   domain.DatasourceKindMetrics,
			dsType: domain.DatasourceTypeVictoriaMetrics,
			url:    strings.TrimRight(strings.TrimSpace(vmURL), "/"),
		},
		{
			uid:    domain.SystemDatasourceUIDVictoriaLogs,
			name:   domain.SystemDatasourceNameVictoriaLogs,
			kind:   domain.DatasourceKindLogs,
			dsType: domain.DatasourceTypeVictoriaLogs,
			url:    strings.TrimRight(strings.TrimSpace(vlURL), "/"),
		},
	}

	for _, b := range bundled {
		// Serialize per kind across replicas/writers so speculative INSERT ON CONFLICT (uid)
		// cannot race on pkey or uq_monitoring_datasources_default_per_kind under READ COMMITTED.
		if err := lockMonitoringDatasourceKindTx(ctx, tx, b.kind); err != nil {
			return err
		}

		var hasDefault bool
		if err := tx.QueryRowContext(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM monitoring_datasources
				WHERE kind = ? AND is_default = TRUE
			)
		`, string(b.kind)).Scan(&hasDefault); err != nil {
			return fmt.Errorf("checking default datasource for kind %s: %w", b.kind, err)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO monitoring_datasources (
				id, uid, name, kind, type, url, is_system, is_default,
				auth_type, basic_username, custom_header_names_json, encrypted_secret,
				tls_skip_verify, timeout_seconds, extra_json, created_by, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, TRUE, ?, 'none', '', '[]'::jsonb, '', FALSE, ?, '{}'::jsonb, NULL, ?, ?)
			ON CONFLICT (uid) DO UPDATE SET
				url = EXCLUDED.url,
				is_system = TRUE,
				updated_at = EXCLUDED.updated_at
		`,
			b.uid,
			b.uid,
			b.name,
			string(b.kind),
			string(b.dsType),
			b.url,
			!hasDefault,
			domain.DatasourceDefaultTimeoutSeconds,
			now,
			now,
		); err != nil {
			return fmt.Errorf("upserting system datasource %s: %w", b.uid, err)
		}

		// If the bundled row already existed with is_default = FALSE and no other row
		// is default for this kind, promote the bundled row so the kind always has a default.
		if !hasDefault {
			if _, err := tx.ExecContext(ctx, `
				UPDATE monitoring_datasources
				SET is_default = TRUE, updated_at = ?
				WHERE uid = ? AND is_default = FALSE
			`, now, b.uid); err != nil {
				return fmt.Errorf("promoting system datasource %s to default: %w", b.uid, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing ensure system datasources: %w", err)
	}
	return nil
}

// Create validates, encrypts secrets, and inserts a new external monitoring datasource.
func (r *MonitoringDatasourceRepo) Create(ctx context.Context, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	if input.Datasource.IsSystem {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}

	ds := input.Datasource
	if strings.TrimSpace(ds.ID) == "" {
		ds.ID = uuid.NewString()
	}
	if strings.TrimSpace(ds.UID) == "" {
		ds.UID = uuid.NewString()
	}
	if err := ds.Validate(); err != nil {
		return nil, err
	}

	encryptedSecret, headerNames, err := r.prepareCreateSecrets(ds.AuthType, input.Secrets)
	if err != nil {
		return nil, err
	}
	ds.EncryptedSecret = encryptedSecret
	ds.CustomHeaderNames = headerNames

	headerNamesJSON, err := marshalHeaderNamesJSON(ds.CustomHeaderNames)
	if err != nil {
		return nil, fmt.Errorf("marshaling custom header names: %w", err)
	}
	extraJSON, err := marshalExtraConfigJSON(ds.Extra)
	if err != nil {
		return nil, fmt.Errorf("marshaling extra config: %w", err)
	}

	now := time.Now().UTC()
	var createdBy sql.NullString
	if ds.CreatedBy != nil && strings.TrimSpace(*ds.CreatedBy) != "" {
		createdBy = sql.NullString{String: strings.TrimSpace(*ds.CreatedBy), Valid: true}
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting create monitoring datasource transaction: %w", err)
	}
	defer tx.Rollback()

	if ds.IsDefault {
		if err := lockMonitoringDatasourceKindTx(ctx, tx, ds.Kind); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE monitoring_datasources
			SET is_default = FALSE, updated_at = ?
			WHERE kind = ? AND is_default = TRUE
		`, now, string(ds.Kind)); err != nil {
			return nil, fmt.Errorf("clearing previous default datasource: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO monitoring_datasources (
			id, uid, name, kind, type, url, is_system, is_default,
			auth_type, basic_username, custom_header_names_json, encrypted_secret,
			tls_skip_verify, timeout_seconds, extra_json, created_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, FALSE, ?, ?, ?, ?::jsonb, ?, ?, ?, ?::jsonb, ?, ?, ?)
	`,
		ds.ID,
		ds.UID,
		ds.Name,
		string(ds.Kind),
		string(ds.Type),
		ds.URL,
		ds.IsDefault,
		string(ds.AuthType),
		ds.BasicUsername,
		headerNamesJSON,
		ds.EncryptedSecret,
		ds.TLSSkipVerify,
		ds.TimeoutSeconds,
		extraJSON,
		createdBy,
		now,
		now,
	); err != nil {
		if isMonitoringDatasourceConflictViolation(err) {
			return nil, domain.ErrMonitoringDatasourceConflict
		}
		return nil, fmt.Errorf("creating monitoring datasource: %w", err)
	}

	created, err := getMonitoringDatasourceByIDTx(ctx, tx, ds.ID)
	if err != nil {
		return nil, fmt.Errorf("reading created monitoring datasource: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing create monitoring datasource: %w", err)
	}
	return created, nil
}

// Update atomically updates a monitoring datasource, protecting system rows from
// structural edits and preserving stored secrets when omitted on unchanged auth_type.
func (r *MonitoringDatasourceRepo) Update(ctx context.Context, id string, input domain.MonitoringDatasourceWrite) (*domain.MonitoringDatasource, error) {
	trimmedID := strings.TrimSpace(id)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting update monitoring datasource transaction: %w", err)
	}
	defer tx.Rollback()

	kind, err := lookupMonitoringDatasourceKindTx(ctx, tx, trimmedID)
	if err != nil {
		return nil, err
	}
	if err := lockMonitoringDatasourceKindTx(ctx, tx, kind); err != nil {
		return nil, err
	}

	existing, err := lockMonitoringDatasourceByIDTx(ctx, tx, trimmedID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()

	if existing.IsSystem {
		updated, err := r.updateSystemDatasourceTx(ctx, tx, existing, input, now)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(); err != nil {
			return nil, fmt.Errorf("committing system datasource update: %w", err)
		}
		r.secrets.InvalidateDatasource(trimmedID)
		return updated, nil
	}

	updated := input.Datasource
	updated.ID = existing.ID
	updated.IsSystem = false
	updated.CreatedBy = existing.CreatedBy
	updated.CreatedAt = existing.CreatedAt
	if strings.TrimSpace(updated.UID) == "" {
		updated.UID = existing.UID
	}
	if strings.TrimSpace(string(updated.Kind)) == "" {
		updated.Kind = existing.Kind
	}

	if err := updated.Validate(); err != nil {
		return nil, err
	}
	if updated.Kind != existing.Kind {
		return nil, errors.New("monitoring datasource kind cannot be changed")
	}
	if existing.IsDefault && !updated.IsDefault {
		return nil, errors.New("cannot unset active default datasource directly; set another datasource as default instead")
	}

	encryptedSecret, headerNames, err := r.resolveUpdateSecrets(existing, updated.AuthType, input.Secrets, input.ClearSecret)
	if err != nil {
		return nil, err
	}
	updated.EncryptedSecret = encryptedSecret
	updated.CustomHeaderNames = headerNames

	headerNamesJSON, err := marshalHeaderNamesJSON(updated.CustomHeaderNames)
	if err != nil {
		return nil, fmt.Errorf("marshaling custom header names: %w", err)
	}
	extraJSON, err := marshalExtraConfigJSON(updated.Extra)
	if err != nil {
		return nil, fmt.Errorf("marshaling extra config: %w", err)
	}

	if updated.IsDefault && !existing.IsDefault {
		if _, err := tx.ExecContext(ctx, `
			UPDATE monitoring_datasources
			SET is_default = FALSE, updated_at = ?
			WHERE kind = ? AND id != ? AND is_default = TRUE
		`, now, string(updated.Kind), updated.ID); err != nil {
			return nil, fmt.Errorf("clearing previous default datasource: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE monitoring_datasources
		SET uid = ?, name = ?, type = ?, url = ?, is_default = ?,
		    auth_type = ?, basic_username = ?, custom_header_names_json = ?::jsonb,
		    encrypted_secret = ?, tls_skip_verify = ?, timeout_seconds = ?,
		    extra_json = ?::jsonb, updated_at = ?
		WHERE id = ?
	`,
		updated.UID,
		updated.Name,
		string(updated.Type),
		updated.URL,
		updated.IsDefault,
		string(updated.AuthType),
		updated.BasicUsername,
		headerNamesJSON,
		updated.EncryptedSecret,
		updated.TLSSkipVerify,
		updated.TimeoutSeconds,
		extraJSON,
		now,
		updated.ID,
	); err != nil {
		if isMonitoringDatasourceConflictViolation(err) {
			return nil, domain.ErrMonitoringDatasourceConflict
		}
		return nil, fmt.Errorf("updating monitoring datasource %s: %w", updated.ID, err)
	}

	result, err := getMonitoringDatasourceByIDTx(ctx, tx, updated.ID)
	if err != nil {
		return nil, fmt.Errorf("reading updated monitoring datasource %s: %w", updated.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing update monitoring datasource: %w", err)
	}

	r.secrets.InvalidateDatasource(updated.ID)
	return result, nil
}

// SetDefault atomically makes id the active default datasource for its kind.
func (r *MonitoringDatasourceRepo) SetDefault(ctx context.Context, id string) (*domain.MonitoringDatasource, error) {
	trimmedID := strings.TrimSpace(id)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("starting set default datasource transaction: %w", err)
	}
	defer tx.Rollback()

	kind, err := lookupMonitoringDatasourceKindTx(ctx, tx, trimmedID)
	if err != nil {
		return nil, err
	}
	if err := lockMonitoringDatasourceKindTx(ctx, tx, kind); err != nil {
		return nil, err
	}

	existing, err := lockMonitoringDatasourceByIDTx(ctx, tx, trimmedID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE monitoring_datasources
		SET is_default = FALSE, updated_at = ?
		WHERE kind = ? AND id != ? AND is_default = TRUE
	`, now, string(existing.Kind), existing.ID); err != nil {
		return nil, fmt.Errorf("clearing previous default datasource: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE monitoring_datasources
		SET is_default = TRUE, updated_at = ?
		WHERE id = ?
	`, now, existing.ID); err != nil {
		return nil, fmt.Errorf("setting default datasource %s: %w", existing.ID, err)
	}

	updated, err := getMonitoringDatasourceByIDTx(ctx, tx, existing.ID)
	if err != nil {
		return nil, fmt.Errorf("reading updated default datasource %s: %w", existing.ID, err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("committing set default datasource: %w", err)
	}
	return updated, nil
}

// Delete removes a non-system datasource. If the deleted datasource was the active default,
// the bundled system datasource for that kind is promoted to default inside the same transaction.
func (r *MonitoringDatasourceRepo) Delete(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting delete monitoring datasource transaction: %w", err)
	}
	defer tx.Rollback()

	kindForLock, err := lookupMonitoringDatasourceKindTx(ctx, tx, trimmedID)
	if err != nil {
		return err
	}
	if err := lockMonitoringDatasourceKindTx(ctx, tx, kindForLock); err != nil {
		return err
	}

	var (
		kind      string
		isSystem  bool
		isDefault bool
	)
	if err := tx.QueryRowContext(ctx, `
		SELECT kind, is_system, is_default
		FROM monitoring_datasources
		WHERE id = ?
		FOR UPDATE
	`, trimmedID).Scan(&kind, &isSystem, &isDefault); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrMonitoringDatasourceNotFound
		}
		return fmt.Errorf("locking monitoring datasource %s for delete: %w", trimmedID, err)
	}

	if isSystem {
		return domain.ErrMonitoringDatasourceSystemProtected
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM monitoring_datasources WHERE id = ?`, trimmedID); err != nil {
		return fmt.Errorf("deleting monitoring datasource %s: %w", trimmedID, err)
	}

	if isDefault {
		systemUID := domain.SystemDatasourceUIDForKind(domain.DatasourceKind(kind))
		if systemUID != "" {
			if _, err := tx.ExecContext(ctx, `
				UPDATE monitoring_datasources
				SET is_default = TRUE, updated_at = ?
				WHERE uid = ?
			`, time.Now().UTC(), systemUID); err != nil {
				return fmt.Errorf("promoting bundled datasource %s after delete: %w", systemUID, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing delete monitoring datasource: %w", err)
	}

	r.secrets.InvalidateDatasource(trimmedID)
	return nil
}

// DecryptSecrets decrypts ds.EncryptedSecret using the bounded, singleflight-coalescing
// SecretCache and returns a deep-cloned DatasourceAuthSecrets value.
func (r *MonitoringDatasourceRepo) DecryptSecrets(ctx context.Context, ds *domain.MonitoringDatasource) (domain.DatasourceAuthSecrets, error) {
	if ds == nil {
		return domain.DatasourceAuthSecrets{}, errors.New("monitoring datasource is required")
	}
	if strings.TrimSpace(ds.EncryptedSecret) == "" {
		return domain.DatasourceAuthSecrets{}, nil
	}
	if r.keyring == nil {
		return domain.DatasourceAuthSecrets{}, errors.New("encryption keyring is required to decrypt monitoring datasource secrets")
	}
	if !crypto.IsEnvelope(ds.EncryptedSecret) {
		return domain.DatasourceAuthSecrets{}, errors.New("monitoring datasource secret is not a valid encryption envelope")
	}

	return r.secrets.GetOrDecrypt(ctx, ds.ID, ds.EncryptedSecret, func() (domain.DatasourceAuthSecrets, error) {
		plaintext, err := r.keyring.DecryptString(ds.EncryptedSecret)
		if err != nil {
			return domain.DatasourceAuthSecrets{}, fmt.Errorf("decrypting monitoring datasource %s secret: %w", ds.ID, err)
		}
		var secrets domain.DatasourceAuthSecrets
		if err := json.Unmarshal([]byte(plaintext), &secrets); err != nil {
			return domain.DatasourceAuthSecrets{}, fmt.Errorf("decoding monitoring datasource %s secret: %w", ds.ID, err)
		}
		return secrets, nil
	})
}

func (r *MonitoringDatasourceRepo) updateSystemDatasourceTx(
	ctx context.Context,
	tx *Tx,
	existing *domain.MonitoringDatasource,
	input domain.MonitoringDatasourceWrite,
	now time.Time,
) (*domain.MonitoringDatasource, error) {
	if input.ClearSecret || (input.Secrets != nil && !input.Secrets.IsEmpty()) {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}

	in := input.Datasource
	if uid := strings.ToLower(strings.TrimSpace(in.UID)); uid != "" && uid != existing.UID {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if name := strings.TrimSpace(in.Name); name != "" && name != existing.Name {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if kind := domain.DatasourceKind(strings.ToLower(strings.TrimSpace(string(in.Kind)))); kind != "" && kind != existing.Kind {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if dsType := domain.DatasourceType(strings.ToLower(strings.TrimSpace(string(in.Type)))); dsType != "" && dsType != existing.Type {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if u := strings.TrimRight(strings.TrimSpace(in.URL), "/"); u != "" && u != existing.URL {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if authType := domain.DatasourceAuthType(strings.ToLower(strings.TrimSpace(string(in.AuthType)))); authType != "" && authType != existing.AuthType {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if strings.TrimSpace(in.BasicUsername) != existing.BasicUsername {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if len(in.CustomHeaderNames) > 0 {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if in.TLSSkipVerify != existing.TLSSkipVerify {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if in.TimeoutSeconds != 0 && in.TimeoutSeconds != existing.TimeoutSeconds {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}
	if strings.TrimSpace(in.Extra.OrgID) != existing.Extra.OrgID {
		return nil, domain.ErrMonitoringDatasourceSystemProtected
	}

	if !in.IsDefault {
		if existing.IsDefault {
			return nil, errors.New("cannot unset active default datasource directly; set another datasource as default instead")
		}
		return getMonitoringDatasourceByIDTx(ctx, tx, existing.ID)
	}

	if !existing.IsDefault {
		if _, err := tx.ExecContext(ctx, `
			UPDATE monitoring_datasources
			SET is_default = FALSE, updated_at = ?
			WHERE kind = ? AND id != ? AND is_default = TRUE
		`, now, string(existing.Kind), existing.ID); err != nil {
			return nil, fmt.Errorf("clearing previous default datasource: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE monitoring_datasources
			SET is_default = TRUE, updated_at = ?
			WHERE id = ?
		`, now, existing.ID); err != nil {
			return nil, fmt.Errorf("setting system datasource %s as default: %w", existing.ID, err)
		}
	}

	return getMonitoringDatasourceByIDTx(ctx, tx, existing.ID)
}

func (r *MonitoringDatasourceRepo) prepareCreateSecrets(
	authType domain.DatasourceAuthType,
	secrets *domain.DatasourceAuthSecrets,
) (string, []string, error) {
	if authType == domain.DatasourceAuthNone {
		return "", []string{}, nil
	}
	if secrets == nil || secrets.IsEmpty() {
		return "", nil, fmt.Errorf("secrets are required for auth_type %q", authType)
	}
	return r.encryptSecrets(authType, *secrets)
}

func (r *MonitoringDatasourceRepo) resolveUpdateSecrets(
	existing *domain.MonitoringDatasource,
	newAuthType domain.DatasourceAuthType,
	secrets *domain.DatasourceAuthSecrets,
	clearSecret bool,
) (string, []string, error) {
	if newAuthType == domain.DatasourceAuthNone {
		return "", []string{}, nil
	}
	if clearSecret {
		return "", []string{}, nil
	}
	if secrets != nil && !secrets.IsEmpty() {
		return r.encryptSecrets(newAuthType, *secrets)
	}
	if newAuthType == existing.AuthType {
		headerNames := make([]string, len(existing.CustomHeaderNames))
		copy(headerNames, existing.CustomHeaderNames)
		return existing.EncryptedSecret, headerNames, nil
	}
	return "", nil, fmt.Errorf("secrets are required when changing auth_type to %q", newAuthType)
}

func (r *MonitoringDatasourceRepo) encryptSecrets(
	authType domain.DatasourceAuthType,
	secrets domain.DatasourceAuthSecrets,
) (string, []string, error) {
	if r.keyring == nil {
		return "", nil, errors.New("encryption keyring is required to store monitoring datasource secrets")
	}
	normalized, headerNames, err := secrets.NormalizeAndValidate(authType)
	if err != nil {
		return "", nil, err
	}
	payload, err := json.Marshal(normalized)
	if err != nil {
		return "", nil, fmt.Errorf("marshaling monitoring datasource secrets: %w", err)
	}
	encrypted, err := r.keyring.EncryptString(string(payload))
	if err != nil {
		return "", nil, fmt.Errorf("encrypting monitoring datasource secrets: %w", err)
	}
	return encrypted, headerNames, nil
}

// --- scanning & SQL helpers ---

type monitoringDatasourceScanner interface {
	Scan(dest ...any) error
}

func lockMonitoringDatasourceByIDTx(ctx context.Context, tx *Tx, id string) (*domain.MonitoringDatasource, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT id, uid, name, kind, type, url, is_system, is_default,
		       auth_type, basic_username, custom_header_names_json, encrypted_secret,
		       tls_skip_verify, timeout_seconds, extra_json,
		       created_by, '' AS created_by_username, created_at, updated_at
		FROM monitoring_datasources
		WHERE id = ?
		FOR UPDATE
	`, id)
	item, err := scanMonitoringDatasource(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDatasourceNotFound
		}
		return nil, fmt.Errorf("locking monitoring datasource %s: %w", id, err)
	}
	return &item, nil
}

func getMonitoringDatasourceByIDTx(ctx context.Context, tx *Tx, id string) (*domain.MonitoringDatasource, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.name, d.kind, d.type, d.url, d.is_system, d.is_default,
		       d.auth_type, d.basic_username, d.custom_header_names_json, d.encrypted_secret,
		       d.tls_skip_verify, d.timeout_seconds, d.extra_json,
		       d.created_by, COALESCE(u.username, ''), d.created_at, d.updated_at
		FROM monitoring_datasources d
		LEFT JOIN users u ON u.id = d.created_by
		WHERE d.id = ?
	`, id)
	item, err := scanMonitoringDatasource(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDatasourceNotFound
		}
		return nil, err
	}
	return &item, nil
}

func scanMonitoringDatasource(scanner monitoringDatasourceScanner) (domain.MonitoringDatasource, error) {
	var (
		item           domain.MonitoringDatasource
		kindStr        string
		typeStr        string
		authTypeStr    string
		headerNamesRaw []byte
		extraRaw       []byte
		createdBy      sql.NullString
		createdUser    string
	)
	err := scanner.Scan(
		&item.ID,
		&item.UID,
		&item.Name,
		&kindStr,
		&typeStr,
		&item.URL,
		&item.IsSystem,
		&item.IsDefault,
		&authTypeStr,
		&item.BasicUsername,
		&headerNamesRaw,
		&item.EncryptedSecret,
		&item.TLSSkipVerify,
		&item.TimeoutSeconds,
		&extraRaw,
		&createdBy,
		&createdUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.MonitoringDatasource{}, err
	}

	item.Kind = domain.DatasourceKind(kindStr)
	item.Type = domain.DatasourceType(typeStr)
	item.AuthType = domain.DatasourceAuthType(authTypeStr)

	if len(headerNamesRaw) > 0 {
		if err := json.Unmarshal(headerNamesRaw, &item.CustomHeaderNames); err != nil {
			return domain.MonitoringDatasource{}, fmt.Errorf("unmarshaling custom_header_names_json: %w", err)
		}
	}
	if item.CustomHeaderNames == nil {
		item.CustomHeaderNames = []string{}
	}

	if len(extraRaw) > 0 {
		if err := json.Unmarshal(extraRaw, &item.Extra); err != nil {
			return domain.MonitoringDatasource{}, fmt.Errorf("unmarshaling extra_json: %w", err)
		}
	}

	if createdBy.Valid {
		v := createdBy.String
		item.CreatedBy = &v
	}
	item.CreatedByUsername = createdUser
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func marshalHeaderNamesJSON(names []string) (string, error) {
	if len(names) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(names)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func marshalExtraConfigJSON(extra domain.DatasourceExtraConfig) (string, error) {
	raw, err := json.Marshal(extra)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	return string(raw), nil
}

// monitoringDatasourceKindLockKey derives a deterministic advisory lock key per DatasourceKind
// so all default-mutating and row-locking transactions for a kind share one lock hierarchy.
func monitoringDatasourceKindLockKey(kind domain.DatasourceKind) int64 {
	sum := sha256.Sum256([]byte("theia.monitoring_datasource.kind:" + string(kind)))
	return int64(binary.BigEndian.Uint64(sum[:8]))
}

func lockMonitoringDatasourceKindTx(ctx context.Context, tx *Tx, kind domain.DatasourceKind) error {
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(?)`, monitoringDatasourceKindLockKey(kind)); err != nil {
		return fmt.Errorf("locking monitoring datasource kind %s: %w", kind, err)
	}
	return nil
}

func lookupMonitoringDatasourceKindTx(ctx context.Context, tx *Tx, id string) (domain.DatasourceKind, error) {
	var kindStr string
	if err := tx.QueryRowContext(ctx, `SELECT kind FROM monitoring_datasources WHERE id = ?`, id).Scan(&kindStr); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", domain.ErrMonitoringDatasourceNotFound
		}
		return "", fmt.Errorf("reading monitoring datasource %s kind: %w", id, err)
	}
	return domain.DatasourceKind(kindStr), nil
}

func isMonitoringDatasourceConflictViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	switch pgErr.ConstraintName {
	case "monitoring_datasources_name_key",
		"monitoring_datasources_uid_key",
		"monitoring_datasources_pkey":
		return true
	default:
		return false
	}
}

// --- bounded Argon2id SecretCache with per-key singleflight coalescing ---

type secretCacheKey struct {
	datasourceID     string
	ciphertextSHA256 [32]byte
}

type decryptFlight struct {
	done        chan struct{}
	secrets     domain.DatasourceAuthSecrets
	err         error
	invalidated bool
}

type datasourceSecretCache struct {
	mu         sync.RWMutex
	maxEntries int
	entries    map[secretCacheKey]domain.DatasourceAuthSecrets
	order      []secretCacheKey
	inflight   map[secretCacheKey]*decryptFlight
}

func newDatasourceSecretCache(maxEntries int) *datasourceSecretCache {
	if maxEntries <= 0 {
		maxEntries = monitoringDatasourceSecretCacheMaxEntries
	}
	return &datasourceSecretCache{
		maxEntries: maxEntries,
		entries:    make(map[secretCacheKey]domain.DatasourceAuthSecrets),
		order:      make([]secretCacheKey, 0, maxEntries),
		inflight:   make(map[secretCacheKey]*decryptFlight),
	}
}

func (c *datasourceSecretCache) GetOrDecrypt(
	ctx context.Context,
	datasourceID string,
	ciphertext string,
	decryptFn func() (domain.DatasourceAuthSecrets, error),
) (domain.DatasourceAuthSecrets, error) {
	key := secretCacheKey{
		datasourceID:     datasourceID,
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
				return domain.DatasourceAuthSecrets{}, flight.err
			}
			return flight.secrets.Clone(), nil
		case <-ctx.Done():
			return domain.DatasourceAuthSecrets{}, ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return domain.DatasourceAuthSecrets{}, err
	}

	flight := &decryptFlight{done: make(chan struct{})}
	c.inflight[key] = flight
	c.mu.Unlock()

	var (
		secrets   domain.DatasourceAuthSecrets
		err       error
		completed bool
	)
	defer func() {
		c.mu.Lock()
		if cur, ok := c.inflight[key]; ok && cur == flight {
			delete(c.inflight, key)
		}
		if !completed {
			flight.err = errors.New("monitoring datasource secret decryption panicked")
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
		return domain.DatasourceAuthSecrets{}, err
	}
	return secrets.Clone(), nil
}

func (c *datasourceSecretCache) InvalidateDatasource(datasourceID string) {
	if c == nil || datasourceID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	kept := c.order[:0]
	for _, key := range c.order {
		if key.datasourceID == datasourceID {
			delete(c.entries, key)
			continue
		}
		kept = append(kept, key)
	}
	c.order = kept

	for key, flight := range c.inflight {
		if key.datasourceID == datasourceID {
			flight.invalidated = true
		}
	}
}

func (c *datasourceSecretCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[secretCacheKey]domain.DatasourceAuthSecrets)
	c.order = c.order[:0]
	for _, flight := range c.inflight {
		flight.invalidated = true
	}
}
