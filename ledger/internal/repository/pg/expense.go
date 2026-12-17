package pg

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"ledger/internal/domain"
)

type ExpenseRepository struct {
	db *sql.DB
}

var _ domain.ExpenseRepository = (*ExpenseRepository)(nil)

func NewExpenseRepository(db *sql.DB) *ExpenseRepository {
	return &ExpenseRepository{db: db}
}

// вставляет расход пользователя и записывает сгенерированный id в tx.ID
func (r *ExpenseRepository) Add(ctx context.Context, userID string, tx *domain.Transaction) error {
	date, _ := time.Parse("2006-01-02", tx.Date)
	const q = `INSERT INTO expenses (user_id, amount, category, description, date)
	           VALUES ($1, $2, $3, $4, $5) RETURNING id`
	if err := conn(ctx, r.db).QueryRowContext(ctx, q, userID, tx.Amount, tx.Category, tx.Description, date).Scan(&tx.ID); err != nil {
		return fmt.Errorf("pg: insert расхода: %w", err)
	}
	return nil
}

// возвращает все расходы пользователя, ORDER BY date DESC, id DESC
func (r *ExpenseRepository) List(ctx context.Context, userID string) ([]domain.Transaction, error) {
	const q = `SELECT id, amount::float8, category, description, date
	           FROM expenses WHERE user_id = $1 ORDER BY date DESC, id DESC`
	rows, err := conn(ctx, r.db).QueryContext(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("pg: список расходов: %w", err)
	}
	defer rows.Close()

	result := make([]domain.Transaction, 0)
	for rows.Next() {
		var (
			tx   domain.Transaction
			desc sql.NullString
			date time.Time
		)
		if err := rows.Scan(&tx.ID, &tx.Amount, &tx.Category, &desc, &date); err != nil {
			return nil, err
		}
		tx.Description = desc.String
		tx.Date = date.Format("2006-01-02")
		result = append(result, tx)
	}
	return result, rows.Err()
}

// возвращает сумму расходов пользователя по категории за [from, to]
func (r *ExpenseRepository) SumByCategoryBetween(ctx context.Context, userID, category, from, to string) (float64, error) {
	const q = `SELECT COALESCE(SUM(amount), 0)::float8 FROM expenses
	           WHERE user_id = $1 AND category = $2 AND date BETWEEN $3::date AND $4::date`
	var sum float64
	if err := conn(ctx, r.db).QueryRowContext(ctx, q, userID, category, from, to).Scan(&sum); err != nil {
		return 0, fmt.Errorf("pg: сумма по категории: %w", err)
	}
	return sum, nil
}

// возвращает суммы расходов пользователя по категориям за [from, to] одним запросом
func (r *ExpenseRepository) SumsByCategoryBetween(ctx context.Context, userID, from, to string) ([]domain.CategorySum, error) {
	const q = `SELECT category, SUM(amount)::float8 FROM expenses
	           WHERE user_id = $1 AND date BETWEEN $2::date AND $3::date
	           GROUP BY category ORDER BY category`
	rows, err := conn(ctx, r.db).QueryContext(ctx, q, userID, from, to)
	if err != nil {
		return nil, fmt.Errorf("pg: суммы по категориям за период: %w", err)
	}
	defer rows.Close()

	result := make([]domain.CategorySum, 0)
	for rows.Next() {
		var cs domain.CategorySum
		if err := rows.Scan(&cs.Category, &cs.Sum); err != nil {
			return nil, err
		}
		result = append(result, cs)
	}
	return result, rows.Err()
}
