package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"ledger/internal/domain"
)

type BudgetRepository struct {
	db *sql.DB
}

var _ domain.BudgetRepository = (*BudgetRepository)(nil)

func NewBudgetRepository(db *sql.DB) *BudgetRepository {
	return &BudgetRepository{db: db}
}

// добавляет или обновляет бюджет категории пользователя
func (r *BudgetRepository) Upsert(ctx context.Context, userID string, b domain.Budget) error {
	const q = `
INSERT INTO budgets (user_id, category, limit_amount, period)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, category)
DO UPDATE SET limit_amount = EXCLUDED.limit_amount,
             period        = EXCLUDED.period`
	if _, err := conn(ctx, r.db).ExecContext(ctx, q, userID, b.Category, b.Limit, b.Period); err != nil {
		return fmt.Errorf("pg: upsert бюджета: %w", err)
	}
	return nil
}

// возвращает бюджет категории и блокирует строку до конца транзакции
// (found=false, если бюджета нет — тогда и блокировать нечего)
func (r *BudgetRepository) GetForUpdate(ctx context.Context, userID, category string) (domain.Budget, bool, error) {
	tx := txFrom(ctx)
	if tx == nil {
		// FOR UPDATE в autocommit отпускает блокировку сразу после запроса
		return domain.Budget{}, false, errNoTx
	}
	const q = `SELECT category, limit_amount::float8, period FROM budgets
	           WHERE user_id = $1 AND category = $2
	           FOR UPDATE`
	var b domain.Budget
	err := tx.QueryRowContext(ctx, q, userID, category).Scan(&b.Category, &b.Limit, &b.Period)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return domain.Budget{}, false, nil
	case err != nil:
		return domain.Budget{}, false, fmt.Errorf("pg: выборка бюджета: %w", err)
	default:
		return b, true, nil
	}
}

// возвращает все бюджеты пользователя, отсортированные по категории
func (r *BudgetRepository) List(ctx context.Context, userID string) ([]domain.Budget, error) {
	const q = `SELECT category, limit_amount::float8, period FROM budgets WHERE user_id = $1 ORDER BY category`
	rows, err := conn(ctx, r.db).QueryContext(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("pg: список бюджетов: %w", err)
	}
	defer rows.Close()

	result := make([]domain.Budget, 0)
	for rows.Next() {
		var b domain.Budget
		if err := rows.Scan(&b.Category, &b.Limit, &b.Period); err != nil {
			return nil, err
		}
		result = append(result, b)
	}
	return result, rows.Err()
}
