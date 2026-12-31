package postgres

// This file defines saved log query repository persistence behavior.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/lollinoo/theia/internal/domain"
)

var _ domain.SavedLogQueryRepository = (*SavedLogQueryRepo)(nil)

// SavedLogQueryRepo persists Log Explorer saved queries in PostgreSQL.
type SavedLogQueryRepo struct {
	db *DB
}

// NewSavedLogQueryRepo creates a PostgreSQL-backed SavedLogQueryRepo.
func NewSavedLogQueryRepo(db *sql.DB) *SavedLogQueryRepo {
	return &SavedLogQueryRepo{db: wrapDB(db)}
}

// ListVisible returns shared queries and personal queries owned by userID,
// ordered with shared queries first and most recently updated first.
func (r *SavedLogQueryRepo) ListVisible(ctx context.Context, userID string) ([]domain.SavedLogQuery, error) {
	rows, err := r.db.QueryContext(ctx, `
		SELECT q.id, q.name, q.description, q.filters_json, q.created_by, COALESCE(u.username, ''),
		       q.is_shared, q.created_at, q.updated_at
		FROM monitoring_saved_log_queries q
		LEFT JOIN users u ON u.id = q.created_by
		WHERE q.is_shared = TRUE OR (q.created_by IS NOT NULL AND q.created_by = ?)
		ORDER BY q.is_shared DESC, q.updated_at DESC
	`, strings.TrimSpace(userID))
	if err != nil {
		return nil, fmt.Errorf("listing saved log queries: %w", err)
	}
	defer rows.Close()

	items := make([]domain.SavedLogQuery, 0)
	for rows.Next() {
		item, err := scanSavedLogQuery(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning saved log query: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating saved log queries: %w", err)
	}
	return items, nil
}

// ListForUser aliases ListVisible for callers using the user-scoped name.
func (r *SavedLogQueryRepo) ListForUser(ctx context.Context, userID string) ([]domain.SavedLogQuery, error) {
	return r.ListVisible(ctx, userID)
}

// GetByID fetches one saved log query by ID.
func (r *SavedLogQueryRepo) GetByID(ctx context.Context, id string) (*domain.SavedLogQuery, error) {
	row := r.db.QueryRowContext(ctx, `
		SELECT q.id, q.name, q.description, q.filters_json, q.created_by, COALESCE(u.username, ''),
		       q.is_shared, q.created_at, q.updated_at
		FROM monitoring_saved_log_queries q
		LEFT JOIN users u ON u.id = q.created_by
		WHERE q.id = ?
	`, strings.TrimSpace(id))

	item, err := scanSavedLogQuery(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrSavedLogQueryNotFound
		}
		return nil, fmt.Errorf("getting saved log query %s: %w", id, err)
	}
	return &item, nil
}

// CountPersonalByUser counts non-shared saved queries owned by userID.
func (r *SavedLogQueryRepo) CountPersonalByUser(ctx context.Context, userID string) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM monitoring_saved_log_queries
		WHERE created_by = ? AND is_shared = FALSE
	`, strings.TrimSpace(userID)).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("counting personal saved log queries: %w", err)
	}
	return count, nil
}

// Create inserts a new saved log query.
func (r *SavedLogQueryRepo) Create(ctx context.Context, query *domain.SavedLogQuery) error {
	if query == nil {
		return errors.New("saved log query is required")
	}
	if strings.TrimSpace(query.ID) == "" {
		query.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if query.CreatedAt.IsZero() {
		query.CreatedAt = now
	}
	if query.UpdatedAt.IsZero() {
		query.UpdatedAt = query.CreatedAt
	}
	filtersJSON := normalizeSavedQueryFiltersJSON(query.FiltersJSON)
	query.FiltersJSON = json.RawMessage(filtersJSON)

	var createdBy sql.NullString
	if query.CreatedBy != nil && strings.TrimSpace(*query.CreatedBy) != "" {
		createdBy = sql.NullString{String: strings.TrimSpace(*query.CreatedBy), Valid: true}
	}

	_, err := r.db.ExecContext(ctx, `
		INSERT INTO monitoring_saved_log_queries
			(id, name, description, filters_json, created_by, is_shared, created_at, updated_at)
		VALUES (?, ?, ?, ?::jsonb, ?, ?, ?, ?)
	`,
		query.ID,
		query.Name,
		query.Description,
		filtersJSON,
		createdBy,
		query.IsShared,
		query.CreatedAt.UTC(),
		query.UpdatedAt.UTC(),
	)
	if err != nil {
		return fmt.Errorf("creating saved log query: %w", err)
	}
	return nil
}

// Update replaces mutable fields of an existing saved log query.
func (r *SavedLogQueryRepo) Update(ctx context.Context, query *domain.SavedLogQuery) error {
	if query == nil {
		return errors.New("saved log query is required")
	}
	if query.UpdatedAt.IsZero() {
		query.UpdatedAt = time.Now().UTC()
	}
	filtersJSON := normalizeSavedQueryFiltersJSON(query.FiltersJSON)
	query.FiltersJSON = json.RawMessage(filtersJSON)

	result, err := r.db.ExecContext(ctx, `
		UPDATE monitoring_saved_log_queries
		SET name = ?, description = ?, filters_json = ?::jsonb, is_shared = ?, updated_at = ?
		WHERE id = ?
	`,
		query.Name,
		query.Description,
		filtersJSON,
		query.IsShared,
		query.UpdatedAt.UTC(),
		strings.TrimSpace(query.ID),
	)
	if err != nil {
		return fmt.Errorf("updating saved log query %s: %w", query.ID, err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking updated saved log query rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrSavedLogQueryNotFound
	}
	return nil
}

// Delete removes a saved log query by ID.
func (r *SavedLogQueryRepo) Delete(ctx context.Context, id string) error {
	result, err := r.db.ExecContext(ctx, `
		DELETE FROM monitoring_saved_log_queries
		WHERE id = ?
	`, strings.TrimSpace(id))
	if err != nil {
		return fmt.Errorf("deleting saved log query %s: %w", id, err)
	}
	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking deleted saved log query rows: %w", err)
	}
	if rowsAffected == 0 {
		return domain.ErrSavedLogQueryNotFound
	}
	return nil
}

type savedLogQueryScanner interface {
	Scan(dest ...any) error
}

func scanSavedLogQuery(scanner savedLogQueryScanner) (domain.SavedLogQuery, error) {
	var (
		item        domain.SavedLogQuery
		filtersRaw  []byte
		createdBy   sql.NullString
		createdUser string
	)
	err := scanner.Scan(
		&item.ID,
		&item.Name,
		&item.Description,
		&filtersRaw,
		&createdBy,
		&createdUser,
		&item.IsShared,
		&item.CreatedAt,
		&item.UpdatedAt,
	)
	if err != nil {
		return domain.SavedLogQuery{}, err
	}
	item.FiltersJSON = json.RawMessage(normalizeSavedQueryFiltersJSON(filtersRaw))
	if createdBy.Valid {
		v := createdBy.String
		item.CreatedBy = &v
	}
	item.CreatedByUsername = createdUser
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

func normalizeSavedQueryFiltersJSON(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	return trimmed
}
