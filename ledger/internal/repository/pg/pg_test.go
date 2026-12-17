package pg

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"ledger/internal/assert"
	"ledger/internal/domain"
	"ledger/internal/service"
	"ledger/internal/userctx"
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
	if _, err := db.Exec(`TRUNCATE expenses, budgets, user_data_versions RESTART IDENTITY`); err != nil {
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
	txm := NewTxManager(db)

	get := func(uid, cat string) (domain.Budget, bool) {
		var (
			b     domain.Budget
			found bool
		)
		assert.NoError(t, txm.WithinTx(ctx, func(ctx context.Context) error {
			var err error
			b, found, err = repo.GetForUpdate(ctx, uid, cat)
			return err
		}))
		return b, found
	}

	// upsert + get
	assert.NoError(t, repo.Upsert(ctx, u1, domain.Budget{Category: "еда", Limit: 5000, Period: "месяц"}))
	b, found := get(u1, "еда")
	assert.True(t, found)
	assert.Equal(t, 5000.0, b.Limit)

	// upsert обновляет
	assert.NoError(t, repo.Upsert(ctx, u1, domain.Budget{Category: "еда", Limit: 7000, Period: "месяц"}))
	b, _ = get(u1, "еда")
	assert.Equal(t, 7000.0, b.Limit)

	// изоляция: у другого пользователя этой категории нет
	_, found = get(u2, "еда")
	assert.True(t, !found)

	// FOR UPDATE вне транзакции бессмысленен — явная ошибка
	_, _, err := repo.GetForUpdate(ctx, u1, "еда")
	assert.Error(t, err)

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

	tx := domain.Transaction{Amount: 1500.50, Category: "еда", Description: "Пятерочка", Date: "2026-09-19"}
	assert.NoError(t, repo.Add(ctx, u1, &tx))
	assert.Equal(t, 1, tx.ID) // RETURNING id

	assert.NoError(t, repo.Add(ctx, u1, &domain.Transaction{Amount: 500, Category: "транспорт", Date: "2026-09-20"}))
	// расход другого пользователя не должен влиять на выборки u1
	assert.NoError(t, repo.Add(ctx, u2, &domain.Transaction{Amount: 999, Category: "еда", Date: "2026-09-19"}))

	// трата вне интервала не учитывается
	assert.NoError(t, repo.Add(ctx, u1, &domain.Transaction{Amount: 70, Category: "еда", Date: "2026-10-01"}))

	sum, err := repo.SumByCategoryBetween(ctx, u1, "еда", "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 1500.50, sum)

	// границы включительно
	sum, err = repo.SumByCategoryBetween(ctx, u1, "еда", "2026-09-19", "2026-10-01")
	assert.NoError(t, err)
	assert.Equal(t, 1570.50, sum)

	sum, err = repo.SumByCategoryBetween(ctx, u1, "еда", "2026-01-01", "2026-12-31")
	assert.NoError(t, err)
	assert.Equal(t, 1570.50, sum)

	list, err := repo.List(ctx, u1)
	assert.NoError(t, err)
	assert.Len(t, list, 3)
	assert.Equal(t, "2026-10-01", list[0].Date) // ORDER BY date DESC
	assert.Equal(t, "2026-09-20", list[1].Date)

	sums, err := repo.SumsByCategoryBetween(ctx, u1, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Len(t, sums, 2)
	assert.Equal(t, domain.CategorySum{Category: "еда", Sum: 1500.50}, sums[0])
	assert.Equal(t, domain.CategorySum{Category: "транспорт", Sum: 500}, sums[1])

	// у второго пользователя по "еда" своя сумма
	sumsU2, err := repo.SumsByCategoryBetween(ctx, u2, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, []domain.CategorySum{{Category: "еда", Sum: 999}}, sumsU2)

	// интервал без расходов
	empty, err := repo.SumsByCategoryBetween(ctx, u1, "2020-01-01", "2020-01-31")
	assert.NoError(t, err)
	assert.Len(t, empty, 0)
}

func TestVersionRepository(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	repo := NewVersionRepository(db)
	txm := NewTxManager(db)

	v, err := repo.Get(ctx, u1)
	assert.NoError(t, err)
	assert.Equal(t, int64(0), v)

	// Bump только в транзакции
	_, err = repo.Bump(ctx, u1)
	assert.Error(t, err)

	for want := int64(1); want <= 2; want++ {
		assert.NoError(t, txm.WithinTx(ctx, func(ctx context.Context) error {
			got, err := repo.Bump(ctx, u1)
			assert.Equal(t, want, got)
			return err
		}))
	}
	v, _ = repo.Get(ctx, u1)
	assert.Equal(t, int64(2), v)

	// откат транзакции откатывает и версию
	boom := errors.New("boom")
	err = txm.WithinTx(ctx, func(ctx context.Context) error {
		if _, err := repo.Bump(ctx, u1); err != nil {
			return err
		}
		return boom
	})
	assert.ErrorIs(t, err, boom)
	v, _ = repo.Get(ctx, u1)
	assert.Equal(t, int64(2), v)

	v2, _ := repo.Get(ctx, u2)
	assert.Equal(t, int64(0), v2)
}

func newPGService(db *sql.DB) service.Service {
	return service.New(service.Deps{
		Budgets:  NewBudgetRepository(db),
		Expenses: NewExpenseRepository(db),
		Versions: NewVersionRepository(db),
		Tx:       NewTxManager(db),
	})
}

// Лимит учитывает период бюджета
func TestService_BudgetLimit_Period(t *testing.T) {
	db := openTestDB(t)
	svc := newPGService(db)
	ctx := userctx.WithUserID(context.Background(), u1)
	add := func(amount float64, cat, date string) error {
		return svc.AddTransaction(ctx, &domain.Transaction{Amount: amount, Category: cat, Date: date})
	}

	assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000, Period: domain.PeriodMonth}))
	assert.NoError(t, add(1000, "еда", "2026-08-31"))
	assert.NoError(t, add(1000, "еда", "2026-09-01"))
	assert.ErrorIs(t, add(1, "еда", "2026-09-30"), domain.ErrBudgetExceeded)

	assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "отпуск", Limit: 1000, Period: domain.PeriodYear}))
	assert.NoError(t, add(600, "отпуск", "2026-01-01"))
	assert.ErrorIs(t, add(401, "отпуск", "2026-12-31"), domain.ErrBudgetExceeded)
	assert.NoError(t, add(400, "отпуск", "2026-12-31"))
	assert.NoError(t, add(1000, "отпуск", "2027-01-01"))
}

// Лимит не превышается при конкурентных добавлениях: без блокировки
// строки бюджета несколько горутин одновременно видели бы «потрачено 0»
// и все проходили бы проверку.
func TestService_BudgetLimit_Concurrent(t *testing.T) {
	db := openTestDB(t)
	svc := newPGService(db)
	ctx := userctx.WithUserID(context.Background(), u1)
	assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000, Period: "месяц"}))

	const n, amount = 30, 100.0
	var (
		wg               sync.WaitGroup
		mu               sync.Mutex
		accepted, denied int
	)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := svc.AddTransaction(ctx, &domain.Transaction{Amount: amount, Category: "еда", Date: "2026-09-19"})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				accepted++
			case errors.Is(err, domain.ErrBudgetExceeded):
				denied++
			default:
				t.Errorf("неожиданная ошибка: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	assert.Equal(t, 10, accepted)
	assert.Equal(t, n-10, denied)
	sum, err := NewExpenseRepository(db).SumByCategoryBetween(context.Background(), u1, "еда", "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 1000.0, sum)

	// версия выросла ровно на число успешных записей (+1 за бюджет)
	v, _ := NewVersionRepository(db).Get(context.Background(), u1)
	assert.Equal(t, int64(11), v)
}

// то же через BulkImport: воркеры конкурируют за одну категорию
func TestService_BulkImport_RespectsLimit(t *testing.T) {
	db := openTestDB(t)
	svc := newPGService(db)
	ctx := userctx.WithUserID(context.Background(), u1)
	assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 500, Period: "месяц"}))

	txs := make([]domain.Transaction, 20)
	for i := range txs {
		txs[i] = domain.Transaction{Amount: 50, Category: "еда", Date: "2026-09-19"}
	}
	summary, err := svc.BulkImport(ctx, txs, 8)
	assert.NoError(t, err)
	assert.Equal(t, 10, summary.Accepted)
	assert.Equal(t, 10, summary.Rejected)
}

// Отчет читается из одного снимка: запись, закоммиченная во время
// построения отчета, в него не попадает (ни частично, ни целиком)
func TestTxManager_SnapshotIsolation(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()
	txm := NewTxManager(db)
	expenses := NewExpenseRepository(db)
	versions := NewVersionRepository(db)
	assert.NoError(t, expenses.Add(ctx, u1, &domain.Transaction{Amount: 100, Category: "еда", Date: "2026-09-19"}))

	err := txm.WithinSnapshot(ctx, func(sctx context.Context) error {
		v1, err := versions.Get(sctx, u1) // первый запрос фиксирует снимок
		if err != nil {
			return err
		}
		// конкурентная запись коммитится вне снимка
		assert.NoError(t, txm.WithinTx(ctx, func(wctx context.Context) error {
			if err := expenses.Add(wctx, u1, &domain.Transaction{Amount: 50, Category: "еда", Date: "2026-09-19"}); err != nil {
				return err
			}
			_, err := versions.Bump(wctx, u1)
			return err
		}))
		sums, err := expenses.SumsByCategoryBetween(sctx, u1, "2026-09-01", "2026-09-30")
		if err != nil {
			return err
		}
		v2, err := versions.Get(sctx, u1)
		if err != nil {
			return err
		}
		assert.Equal(t, 100.0, sums[0].Sum) // новой записи не видно
		assert.Equal(t, v1, v2)
		return nil
	})
	assert.NoError(t, err)

	// снимок только для чтения
	err = txm.WithinSnapshot(ctx, func(sctx context.Context) error {
		return expenses.Add(sctx, u1, &domain.Transaction{Amount: 1, Category: "еда", Date: "2026-09-19"})
	})
	assert.Error(t, err)
}
