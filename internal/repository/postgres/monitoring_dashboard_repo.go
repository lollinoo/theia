package postgres

// This file implements PostgreSQL persistence for built-in and custom
// declarative Monitoring Dashboards.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/lollinoo/theia/internal/domain"
)

var _ domain.MonitoringDashboardRepository = (*MonitoringDashboardRepo)(nil)

const monitoringDashboardsBuiltinSyncLockKey = "monitoring_dashboards:builtin_sync"

// MonitoringDashboardRepo persists monitoring dashboards in PostgreSQL.
type MonitoringDashboardRepo struct {
	db *DB
}

// NewMonitoringDashboardRepo creates a PostgreSQL-backed MonitoringDashboardRepo.
func NewMonitoringDashboardRepo(db *sql.DB) *MonitoringDashboardRepo {
	return &MonitoringDashboardRepo{db: wrapDB(db)}
}

// List returns lightweight dashboard summaries matching filter (without loading full spec_json)
// along with all distinct visible folders sorted alphabetically.
func (r *MonitoringDashboardRepo) List(ctx context.Context, filter domain.DashboardListFilter) ([]domain.DashboardSummary, []string, error) {
	whereClauses := make([]string, 0, 5)
	args := make([]any, 0, 8)

	permClause, permArgs := buildDashboardPermissionClause(filter.AllowedPerms)
	if permClause != "" {
		whereClauses = append(whereClauses, permClause)
		args = append(args, permArgs...)
	}

	if folder := strings.TrimSpace(filter.Folder); folder != "" {
		whereClauses = append(whereClauses, "d.folder = ?")
		args = append(args, folder)
	}

	if tag := strings.ToLower(strings.TrimSpace(filter.Tag)); tag != "" {
		tagJSON, err := json.Marshal([]string{tag})
		if err != nil {
			return nil, nil, fmt.Errorf("marshaling tag filter: %w", err)
		}
		whereClauses = append(whereClauses, "d.tags_json @> ?::jsonb")
		args = append(args, string(tagJSON))
	}

	if search := strings.TrimSpace(filter.Search); search != "" {
		pattern := "%" + escapeILIKEPattern(search) + "%"
		whereClauses = append(whereClauses, `(d.title ILIKE ? ESCAPE '\' OR d.description ILIKE ? ESCAPE '\' OR d.uid ILIKE ? ESCAPE '\')`)
		args = append(args, pattern, pattern, pattern)
	}

	if filter.IsBuiltin != nil {
		whereClauses = append(whereClauses, "d.is_builtin = ?")
		args = append(args, *filter.IsBuiltin)
	}

	query := `
		SELECT d.id, d.uid, d.title, d.description, d.folder, d.tags_json,
		       d.is_builtin, d.builtin_version, d.required_permission, d.schema_version,
		       COALESCE((
		           SELECT COUNT(*)
		           FROM jsonb_array_elements(
		               CASE WHEN jsonb_typeof(d.spec_json->'panels') = 'array' THEN d.spec_json->'panels' ELSE '[]'::jsonb END
		           ) p
		           WHERE COALESCE(p->>'type', '') <> 'row'
		       ), 0) AS panel_count,
		       d.created_by, COALESCE(cu.username, ''),
		       d.updated_by, COALESCE(uu.username, ''),
		       d.created_at, d.updated_at
		FROM monitoring_dashboards d
		LEFT JOIN users cu ON cu.id = d.created_by
		LEFT JOIN users uu ON uu.id = d.updated_by`
	if len(whereClauses) > 0 {
		query += "\n\t\tWHERE " + strings.Join(whereClauses, " AND ")
	}
	query += "\n\t\tORDER BY d.is_builtin DESC, d.folder ASC, d.title ASC, d.id ASC"

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, fmt.Errorf("listing monitoring dashboards: %w", err)
	}
	defer rows.Close()

	items := make([]domain.DashboardSummary, 0)
	for rows.Next() {
		item, err := scanDashboardSummary(rows)
		if err != nil {
			return nil, nil, fmt.Errorf("scanning monitoring dashboard summary: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("iterating monitoring dashboard summaries: %w", err)
	}

	folders, err := r.listVisibleFolders(ctx, permClause, permArgs)
	if err != nil {
		return nil, nil, err
	}

	return items, folders, nil
}

func (r *MonitoringDashboardRepo) listVisibleFolders(ctx context.Context, permClause string, permArgs []any) ([]string, error) {
	query := `SELECT DISTINCT d.folder FROM monitoring_dashboards d`
	if permClause != "" {
		query += ` WHERE ` + permClause
	}
	query += ` ORDER BY d.folder ASC`

	rows, err := r.db.QueryContext(ctx, query, permArgs...)
	if err != nil {
		return nil, fmt.Errorf("listing monitoring dashboard folders: %w", err)
	}
	defer rows.Close()

	folders := make([]string, 0)
	for rows.Next() {
		var folder string
		if err := rows.Scan(&folder); err != nil {
			return nil, fmt.Errorf("scanning monitoring dashboard folder: %w", err)
		}
		if folder != "" {
			folders = append(folders, folder)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating monitoring dashboard folders: %w", err)
	}
	return folders, nil
}

// GetByID fetches one full monitoring dashboard by primary ID.
func (r *MonitoringDashboardRepo) GetByID(ctx context.Context, id string) (*domain.MonitoringDashboard, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.title, d.description, d.folder, d.tags_json,
		       d.is_builtin, d.builtin_version, d.required_permission, d.schema_version,
		       d.spec_json,
		       d.created_by, COALESCE(cu.username, ''),
		       d.updated_by, COALESCE(uu.username, ''),
		       d.created_at, d.updated_at
		FROM monitoring_dashboards d
		LEFT JOIN users cu ON cu.id = d.created_by
		LEFT JOIN users uu ON uu.id = d.updated_by
		WHERE d.id = ?
	`, strings.TrimSpace(id))

	item, err := scanMonitoringDashboard(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDashboardNotFound
		}
		return nil, fmt.Errorf("getting monitoring dashboard %s: %w", id, err)
	}
	return &item, nil
}

// GetByUID fetches one full monitoring dashboard by stable UID.
func (r *MonitoringDashboardRepo) GetByUID(ctx context.Context, uid string) (*domain.MonitoringDashboard, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT d.id, d.uid, d.title, d.description, d.folder, d.tags_json,
		       d.is_builtin, d.builtin_version, d.required_permission, d.schema_version,
		       d.spec_json,
		       d.created_by, COALESCE(cu.username, ''),
		       d.updated_by, COALESCE(uu.username, ''),
		       d.created_at, d.updated_at
		FROM monitoring_dashboards d
		LEFT JOIN users cu ON cu.id = d.created_by
		LEFT JOIN users uu ON uu.id = d.updated_by
		WHERE d.uid = ?
	`, strings.ToLower(strings.TrimSpace(uid)))

	item, err := scanMonitoringDashboard(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDashboardNotFound
		}
		return nil, fmt.Errorf("getting monitoring dashboard by uid %s: %w", uid, err)
	}
	return &item, nil
}

// Create validates and inserts a new custom monitoring dashboard.
// It always forces IsBuiltin=false and BuiltinVersion=0 and generates ID/UID when omitted.
func (r *MonitoringDashboardRepo) Create(ctx context.Context, dashboard *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	if dashboard == nil {
		return nil, errors.New("monitoring dashboard is required")
	}

	d := *dashboard
	d.IsBuiltin = false
	d.BuiltinVersion = 0
	if strings.TrimSpace(d.ID) == "" {
		d.ID = uuid.NewString()
	}
	if strings.TrimSpace(d.UID) == "" {
		d.UID = generateMonitoringDashboardUID(d.Title)
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}

	tagsJSON, err := marshalDashboardTagsJSON(d.Tags)
	if err != nil {
		return nil, fmt.Errorf("marshaling monitoring dashboard tags: %w", err)
	}
	specJSON, err := marshalDashboardSpecJSON(d.Spec)
	if err != nil {
		return nil, fmt.Errorf("marshaling monitoring dashboard spec: %w", err)
	}

	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = d.CreatedAt
	}

	createdBy := nullableTrimmedString(d.CreatedBy)
	updatedBy := nullableTrimmedString(d.UpdatedBy)

	if _, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_dashboards (
			id, uid, title, description, folder, tags_json,
			is_builtin, builtin_version, required_permission, schema_version, spec_json,
			created_by, updated_by, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?::jsonb, FALSE, 0, ?, ?, ?::jsonb, ?, ?, ?, ?)
	`,
		d.ID,
		d.UID,
		d.Title,
		d.Description,
		d.Folder,
		tagsJSON,
		d.RequiredPermission,
		d.SchemaVersion,
		specJSON,
		createdBy,
		updatedBy,
		d.CreatedAt.UTC(),
		d.UpdatedAt.UTC(),
	); err != nil {
		if isMonitoringDashboardConflictViolation(err) {
			return nil, domain.ErrMonitoringDashboardConflict
		}
		return nil, fmt.Errorf("creating monitoring dashboard: %w", err)
	}

	return r.GetByID(ctx, d.ID)
}

// Update replaces mutable fields of a custom monitoring dashboard.
// Built-in dashboards are rejected with ErrMonitoringDashboardBuiltinProtected.
func (r *MonitoringDashboardRepo) Update(ctx context.Context, id string, dashboard *domain.MonitoringDashboard) (*domain.MonitoringDashboard, error) {
	if dashboard == nil {
		return nil, errors.New("monitoring dashboard is required")
	}

	trimmedID := strings.TrimSpace(id)
	var (
		isBuiltin   bool
		existingUID string
	)
	if err := r.db.QueryRowContext(ctx, `
		SELECT is_builtin, uid FROM monitoring_dashboards WHERE id = ?
	`, trimmedID).Scan(&isBuiltin, &existingUID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrMonitoringDashboardNotFound
		}
		return nil, fmt.Errorf("checking monitoring dashboard %s before update: %w", trimmedID, err)
	}
	if isBuiltin {
		return nil, domain.ErrMonitoringDashboardBuiltinProtected
	}

	d := *dashboard
	d.ID = trimmedID
	d.IsBuiltin = false
	d.BuiltinVersion = 0
	if strings.TrimSpace(d.UID) == "" {
		d.UID = existingUID
	}
	if err := d.Validate(); err != nil {
		return nil, err
	}

	tagsJSON, err := marshalDashboardTagsJSON(d.Tags)
	if err != nil {
		return nil, fmt.Errorf("marshaling monitoring dashboard tags: %w", err)
	}
	specJSON, err := marshalDashboardSpecJSON(d.Spec)
	if err != nil {
		return nil, fmt.Errorf("marshaling monitoring dashboard spec: %w", err)
	}

	now := time.Now().UTC()
	updatedBy := nullableTrimmedString(d.UpdatedBy)

	res, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_dashboards
		SET uid = ?, title = ?, description = ?, folder = ?, tags_json = ?::jsonb,
		    required_permission = ?, schema_version = ?, spec_json = ?::jsonb,
		    updated_by = ?, updated_at = ?
		WHERE id = ? AND is_builtin = FALSE
	`,
		d.UID,
		d.Title,
		d.Description,
		d.Folder,
		tagsJSON,
		d.RequiredPermission,
		d.SchemaVersion,
		specJSON,
		updatedBy,
		now,
		trimmedID,
	)
	if err != nil {
		if isMonitoringDashboardConflictViolation(err) {
			return nil, domain.ErrMonitoringDashboardConflict
		}
		return nil, fmt.Errorf("updating monitoring dashboard %s: %w", trimmedID, err)
	}

	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("checking updated monitoring dashboard rows: %w", err)
	}
	if rowsAffected == 0 {
		return nil, domain.ErrMonitoringDashboardNotFound
	}

	return r.GetByID(ctx, trimmedID)
}

// Delete removes a custom monitoring dashboard by ID.
// Built-in dashboards are rejected with ErrMonitoringDashboardBuiltinProtected.
func (r *MonitoringDashboardRepo) Delete(ctx context.Context, id string) error {
	trimmedID := strings.TrimSpace(id)
	var isBuiltin bool
	if err := r.db.QueryRowContext(ctx, `
		SELECT is_builtin FROM monitoring_dashboards WHERE id = ?
	`, trimmedID).Scan(&isBuiltin); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrMonitoringDashboardNotFound
		}
		return fmt.Errorf("checking monitoring dashboard %s before delete: %w", trimmedID, err)
	}
	if isBuiltin {
		return domain.ErrMonitoringDashboardBuiltinProtected
	}

	res, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_dashboards
		WHERE id = ? AND is_builtin = FALSE
	`, trimmedID)
	if err != nil {
		return fmt.Errorf("deleting monitoring dashboard %s: %w", trimmedID, err)
	}
	rowsAffected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking deleted monitoring dashboard rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrMonitoringDashboardNotFound
	}
	return nil
}

// SyncBuiltinDashboards idempotently inserts missing built-in presets and upgrades
// existing built-in presets only when builtin_version strictly increases.
// A transaction-scoped PostgreSQL advisory lock serializes multi-replica startups.
func (r *MonitoringDashboardRepo) SyncBuiltinDashboards(ctx context.Context, builtins []domain.MonitoringDashboard) error {
	validated := make([]domain.MonitoringDashboard, 0, len(builtins))
	for i := range builtins {
		b := builtins[i]
		if !b.IsBuiltin {
			return fmt.Errorf("sync builtin dashboard %q: is_builtin must be true", b.UID)
		}
		if err := b.Validate(); err != nil {
			return fmt.Errorf("validating builtin dashboard %q: %w", b.UID, err)
		}
		if b.ID == "" {
			b.ID = b.UID
		}
		validated = append(validated, b)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("starting builtin dashboard sync transaction: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext(?))`, monitoringDashboardsBuiltinSyncLockKey); err != nil {
		return fmt.Errorf("acquiring builtin dashboard sync advisory lock: %w", err)
	}

	now := time.Now().UTC()
	for _, b := range validated {
		tagsJSON, err := marshalDashboardTagsJSON(b.Tags)
		if err != nil {
			return fmt.Errorf("marshaling builtin dashboard %s tags: %w", b.UID, err)
		}
		specJSON, err := marshalDashboardSpecJSON(b.Spec)
		if err != nil {
			return fmt.Errorf("marshaling builtin dashboard %s spec: %w", b.UID, err)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO monitoring_dashboards (
				id, uid, title, description, folder, tags_json,
				is_builtin, builtin_version, required_permission, schema_version, spec_json,
				created_at, updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?::jsonb, TRUE, ?, ?, ?, ?::jsonb, ?, ?)
			ON CONFLICT (uid) DO UPDATE SET
				title = EXCLUDED.title,
				description = EXCLUDED.description,
				folder = EXCLUDED.folder,
				tags_json = EXCLUDED.tags_json,
				builtin_version = EXCLUDED.builtin_version,
				required_permission = EXCLUDED.required_permission,
				schema_version = EXCLUDED.schema_version,
				spec_json = EXCLUDED.spec_json,
				updated_at = EXCLUDED.updated_at
			WHERE monitoring_dashboards.is_builtin = TRUE
			  AND monitoring_dashboards.builtin_version < EXCLUDED.builtin_version
		`,
			b.ID,
			b.UID,
			b.Title,
			b.Description,
			b.Folder,
			tagsJSON,
			b.BuiltinVersion,
			b.RequiredPermission,
			b.SchemaVersion,
			specJSON,
			now,
			now,
		); err != nil {
			return fmt.Errorf("syncing builtin dashboard %s: %w", b.UID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing builtin dashboard sync: %w", err)
	}
	return nil
}

// --- scanning & SQL helpers ---

type monitoringDashboardScanner interface {
	Scan(dest ...any) error
}

func scanDashboardSummary(scanner monitoringDashboardScanner) (domain.DashboardSummary, error) {
	var (
		item        domain.DashboardSummary
		tagsRaw     []byte
		createdBy   sql.NullString
		createdUser string
		updatedBy   sql.NullString
		updatedUser string
	)
	err := scanner.Scan(
		&item.ID,
		&item.UID,
		&item.Title,
		&item.Description,
		&item.Folder,
		&tagsRaw,
		&item.IsBuiltin,
		&item.BuiltinVersion,
		&item.RequiredPermission,
		&item.SchemaVersion,
		&item.PanelCount,
		&createdBy,
		&createdUser,
		&updatedBy,
		&updatedUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.DashboardSummary{}, err
	}

	if len(tagsRaw) > 0 {
		if err := json.Unmarshal(tagsRaw, &item.Tags); err != nil {
			return domain.DashboardSummary{}, fmt.Errorf("unmarshaling tags_json: %w", err)
		}
	}
	if item.Tags == nil {
		item.Tags = []string{}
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

func scanMonitoringDashboard(scanner monitoringDashboardScanner) (domain.MonitoringDashboard, error) {
	var (
		item        domain.MonitoringDashboard
		tagsRaw     []byte
		specRaw     []byte
		createdBy   sql.NullString
		createdUser string
		updatedBy   sql.NullString
		updatedUser string
	)
	err := scanner.Scan(
		&item.ID,
		&item.UID,
		&item.Title,
		&item.Description,
		&item.Folder,
		&tagsRaw,
		&item.IsBuiltin,
		&item.BuiltinVersion,
		&item.RequiredPermission,
		&item.SchemaVersion,
		&specRaw,
		&createdBy,
		&createdUser,
		&updatedBy,
		&updatedUser,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.MonitoringDashboard{}, err
	}

	if len(tagsRaw) > 0 {
		if err := json.Unmarshal(tagsRaw, &item.Tags); err != nil {
			return domain.MonitoringDashboard{}, fmt.Errorf("unmarshaling tags_json: %w", err)
		}
	}
	if item.Tags == nil {
		item.Tags = []string{}
	}
	if len(specRaw) > 0 {
		if err := json.Unmarshal(specRaw, &item.Spec); err != nil {
			return domain.MonitoringDashboard{}, fmt.Errorf("unmarshaling spec_json: %w", err)
		}
	}
	if item.Spec.Variables == nil {
		item.Spec.Variables = []domain.DashboardVariable{}
	}
	if item.Spec.Panels == nil {
		item.Spec.Panels = []domain.DashboardPanel{}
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

func buildDashboardPermissionClause(allowedPerms map[string]bool) (string, []any) {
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
		return "d.required_permission = ''", nil
	}
	sort.Strings(perms)
	placeholders := make([]string, len(perms))
	args := make([]any, len(perms))
	for i, p := range perms {
		placeholders[i] = "?"
		args[i] = p
	}
	return fmt.Sprintf("(d.required_permission = '' OR d.required_permission IN (%s))", strings.Join(placeholders, ", ")), args
}

func marshalDashboardTagsJSON(tags []string) (string, error) {
	if len(tags) == 0 {
		return "[]", nil
	}
	raw, err := json.Marshal(tags)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func marshalDashboardSpecJSON(spec domain.DashboardSpec) (string, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return "", err
	}
	if len(raw) == 0 || string(raw) == "null" {
		return "{}", nil
	}
	return string(raw), nil
}

func nullableTrimmedString(ptr *string) sql.NullString {
	if ptr == nil {
		return sql.NullString{}
	}
	trimmed := strings.TrimSpace(*ptr)
	if trimmed == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: trimmed, Valid: true}
}

func escapeILIKEPattern(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

func generateMonitoringDashboardUID(title string) string {
	suffix := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	slug := slugifyDashboardTitle(title)
	if slug == "" || strings.HasPrefix(slug, "builtin-") || slug == "builtin" {
		return "dash-" + suffix
	}
	maxPrefixLen := domain.DashboardMaxUIDLength - len(suffix) - 1
	if len(slug) > maxPrefixLen {
		slug = strings.TrimRight(slug[:maxPrefixLen], "-_")
	}
	if slug == "" {
		return "dash-" + suffix
	}
	return slug + "-" + suffix
}

func slugifyDashboardTitle(title string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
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

func isMonitoringDashboardConflictViolation(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return true
}
