package pg

import (
	"context"
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"ledger/internal/assert"
	"ledger/internal/domain"
)

// Подключается к тестовой БД. Если PostgreSQL недоступен, тест пропускается
func openTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		dsn = "postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable"
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Skipf("пропуск: sql.Open: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		t.Skipf("пропуск: PostgreSQL недоступен (%v)", err)
	}
	if _, err := db.Exec(`TRUNCATE expenses, budgets RESTART IDENTITY`); err != nil {
		t.Fatalf("TRUNCATE: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

const u1, u2 = "user-1", "user-2"

func TestBudgetRepository(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewBudgetRepository(db)

	// upsert + get
	assert.NoError(t, repo.Upsert(ctx, u1, domain.Budget{Category: "еда", Limit: 5000, Period: "месяц"}))
	b, found, err := repo.GetByCategory(ctx, u1, "еда")
	assert.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 5000.0, b.Limit)

	// upsert обновляет
	assert.NoError(t, repo.Upsert(ctx, u1, domain.Budget{Category: "еда", Limit: 7000, Period: "месяц"}))
	b, _, _ = repo.GetByCategory(ctx, u1, "еда")
	assert.Equal(t, 7000.0, b.Limit)

	// изоляция: у другого пользователя этой категории нет
	_, found, err = repo.GetByCategory(ctx, u2, "еда")
	assert.NoError(t, err)
	assert.True(t, !found)

	list, err := repo.List(ctx, u1)
	assert.NoError(t, err)
	assert.Len(t, list, 1)
	list2, _ := repo.List(ctx, u2)
	assert.Len(t, list2, 0)
}

func TestExpenseRepository(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewExpenseRepository(db)

	tx := domain.Transaction{Amount: 1500.50, Category: "еда", Description: "Пятёрочка", Date: "2026-09-19"}
	assert.NoError(t, repo.Add(ctx, u1, &tx))
	assert.Equal(t, 1, tx.ID) // RETURNING id

	assert.NoError(t, repo.Add(ctx, u1, &domain.Transaction{Amount: 500, Category: "транспорт", Date: "2026-09-20"}))
	// расход другого пользователя не должен влиять на выборки u1
	assert.NoError(t, repo.Add(ctx, u2, &domain.Transaction{Amount: 999, Category: "еда", Date: "2026-09-19"}))

	sum, err := repo.SumByCategory(ctx, u1, "еда")
	assert.NoError(t, err)
	assert.Equal(t, 1500.50, sum)

	list, err := repo.List(ctx, u1)
	assert.NoError(t, err)
	assert.Len(t, list, 2)
	assert.Equal(t, "2026-09-20", list[0].Date) // ORDER BY date DESC

	cats, err := repo.CategoriesBetween(ctx, u1, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Len(t, cats, 2)

	sumEda, err := repo.SumByCategoryBetween(ctx, u1, "еда", "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 1500.50, sumEda)

	// у второго пользователя по "еда" своя сумма
	sumU2, err := repo.SumByCategoryBetween(ctx, u2, "еда", "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 999.0, sumU2)
}
