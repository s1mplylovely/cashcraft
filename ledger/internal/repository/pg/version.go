package pg

import (
	"context"
	"database/sql"
	"fmt"

	"ledger/internal/domain"
)

// версия данных пользователя в таблице user_data_versions
type VersionRepository struct {
	db *sql.DB
}

var _ domain.VersionRepository = (*VersionRepository)(nil)

func NewVersionRepository(db *sql.DB) *VersionRepository {
	return &VersionRepository{db: db}
}

func (r *VersionRepository) Get(ctx context.Context, userID string) (int64, error) {
	// агрегат без GROUP BY всегда возвращает строку: 0, если записи нет
	const q = `SELECT COALESCE(MAX(version), 0) FROM user_data_versions WHERE user_id = $1`
	var v int64
	if err := conn(ctx, r.db).QueryRowContext(ctx, q, userID).Scan(&v); err != nil {
		return 0, fmt.Errorf("pg: версия данных: %w", err)
	}
	return v, nil
}

// Bump блокирует строку версии пользователя до конца транзакции, поэтому
// вызывается последним шагом записи (единый порядок блокировок: бюджет → версия)
func (r *VersionRepository) Bump(ctx context.Context, userID string) (int64, error) {
	if txFrom(ctx) == nil {
		return 0, errNoTx
	}
	const q = `
INSERT INTO user_data_versions (user_id, version) VALUES ($1, 1)
ON CONFLICT (user_id) DO UPDATE SET version = user_data_versions.version + 1
RETURNING version`
	var v int64
	if err := conn(ctx, r.db).QueryRowContext(ctx, q, userID).Scan(&v); err != nil {
		return 0, fmt.Errorf("pg: увеличение версии: %w", err)
	}
	return v, nil
}
