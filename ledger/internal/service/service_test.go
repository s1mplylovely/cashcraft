package service

import (
	"context"
	"testing"

	"ledger/internal/assert"
	"ledger/internal/domain"
	"ledger/internal/testfakes"
	"ledger/internal/userctx"
)

// набор фейков и сервис поверх них
type fixture struct {
	budgets  *testfakes.BudgetRepo
	expenses *testfakes.ExpenseRepo
	versions *testfakes.VersionRepo
	svc      Service
}

func newFixture(cache Cache, m CacheMetrics) *fixture {
	f := &fixture{
		budgets:  testfakes.NewBudgetRepo(),
		expenses: testfakes.NewExpenseRepo(),
		versions: testfakes.NewVersionRepo(),
	}
	f.svc = New(Deps{
		Budgets: f.budgets, Expenses: f.expenses, Versions: f.versions, Tx: &testfakes.TxManager{},
		Cache: cache, Metrics: m,
	})
	return f
}

func newTestService() Service { return newFixture(nil, nil).svc }

// возвращает контекст с идентификатором пользователя
func ctxFor(userID string) context.Context {
	return userctx.WithUserID(context.Background(), userID)
}

// проверяет бизнес-правило бюджета
func TestService_BudgetRule(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := newTestService()
	if err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 5000, Period: "месяц"}); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}

	t.Run("в пределах лимита", func(t *testing.T) {
		tx := domain.Transaction{Amount: 1500.50, Category: "еда", Date: "2026-09-19"}
		assert.NoError(t, svc.AddTransaction(ctx, &tx))
		assert.Equal(t, 1, tx.ID)
		tx2 := domain.Transaction{Amount: 1000, Category: "еда", Date: "2026-09-20"}
		assert.NoError(t, svc.AddTransaction(ctx, &tx2))
		list, _ := svc.ListTransactions(ctx)
		assert.Len(t, list, 2)
	})

	t.Run("превышение лимита", func(t *testing.T) {
		tx := domain.Transaction{Amount: 4000, Category: "еда", Date: "2026-09-21"}
		assert.ErrorIs(t, svc.AddTransaction(ctx, &tx), domain.ErrBudgetExceeded)
		list, _ := svc.ListTransactions(ctx)
		assert.Len(t, list, 2)
	})
}

// лимит сравнивается с тратами только за календарный период бюджета,
// в который попадает дата транзакции
func TestService_BudgetRule_Period(t *testing.T) {
	t.Parallel()

	add := func(svc Service, ctx context.Context, amount float64, cat, date string) error {
		return svc.AddTransaction(ctx, &domain.Transaction{Amount: amount, Category: cat, Date: date})
	}

	t.Run("месяц", func(t *testing.T) {
		t.Parallel()
		ctx, svc := ctxFor("u1"), newTestService()
		assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000, Period: domain.PeriodMonth}))

		assert.NoError(t, add(svc, ctx, 900, "еда", "2026-08-31"))
		// сентябрь — новый месяц: августовские траты не учитываются
		assert.NoError(t, add(svc, ctx, 1000, "еда", "2026-09-01"))
		assert.ErrorIs(t, add(svc, ctx, 0.01, "еда", "2026-09-30"), domain.ErrBudgetExceeded)
		// в августе еще есть 100
		assert.NoError(t, add(svc, ctx, 100, "еда", "2026-08-15"))
		assert.ErrorIs(t, add(svc, ctx, 1, "еда", "2026-08-01"), domain.ErrBudgetExceeded)
		// тот же месяц другого года — отдельный период
		assert.NoError(t, add(svc, ctx, 1000, "еда", "2025-09-10"))
	})

	t.Run("год", func(t *testing.T) {
		t.Parallel()
		ctx, svc := ctxFor("u1"), newTestService()
		assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "отпуск", Limit: 1000, Period: domain.PeriodYear}))

		// траты из разных месяцев одного года суммируются
		assert.NoError(t, add(svc, ctx, 600, "отпуск", "2026-01-10"))
		assert.ErrorIs(t, add(svc, ctx, 500, "отпуск", "2026-12-31"), domain.ErrBudgetExceeded)
		assert.NoError(t, add(svc, ctx, 400, "отпуск", "2026-12-31"))
		// следующий год — лимит снова целиком
		assert.NoError(t, add(svc, ctx, 1000, "отпуск", "2027-01-01"))
	})

	t.Run("смена периода месяц -> год", func(t *testing.T) {
		t.Parallel()
		ctx, svc := ctxFor("u1"), newTestService()
		assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000, Period: domain.PeriodMonth}))
		assert.NoError(t, add(svc, ctx, 800, "еда", "2026-03-10"))
		assert.NoError(t, add(svc, ctx, 800, "еда", "2026-04-10"))
		// годовой лимит 2000: уже потрачено 1600 за год
		assert.NoError(t, svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 2000, Period: domain.PeriodYear}))
		assert.ErrorIs(t, add(svc, ctx, 500, "еда", "2026-05-10"), domain.ErrBudgetExceeded)
		assert.NoError(t, add(svc, ctx, 400, "еда", "2026-05-10"))
	})

	t.Run("без периода — ошибка валидации", func(t *testing.T) {
		t.Parallel()
		ctx, svc := ctxFor("u1"), newTestService()
		err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000})
		assert.ErrorIs(t, err, domain.ErrInvalidPeriod)
		assert.True(t, domain.IsValidation(err))
	})
}

// проверяет, что данные разных пользователей не пересекаются
func TestService_UserIsolation(t *testing.T) {
	t.Parallel()
	svc := newTestService()
	a, b := ctxFor("alice"), ctxFor("bob")

	// у alice свой бюджет и расход
	assert.NoError(t, svc.SetBudget(a, domain.Budget{Category: "еда", Limit: 1000, Period: "месяц"}))
	assert.NoError(t, svc.AddTransaction(a, &domain.Transaction{Amount: 900, Category: "еда", Date: "2026-09-19"}))

	// bob не видит данные alice
	bobTxs, _ := svc.ListTransactions(b)
	assert.Len(t, bobTxs, 0)
	bobBudgets, _ := svc.ListBudgets(b)
	assert.Len(t, bobBudgets, 0)

	// лимит alice не ограничивает bob (у bob бюджета по "еда" нет)
	assert.NoError(t, svc.AddTransaction(b, &domain.Transaction{Amount: 5000, Category: "еда", Date: "2026-09-19"}))

	// у alice по-прежнему одна транзакция
	aliceTxs, _ := svc.ListTransactions(a)
	assert.Len(t, aliceTxs, 1)

	// отчеты раздельные
	repA, err := svc.GetReportSummary(a, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 900.0, repA.Total)
	repB, err := svc.GetReportSummary(b, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 5000.0, repB.Total)
}

// проверяет конкурентный импорт
func TestService_BulkImport(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := newTestService()
	if err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 3000, Period: "месяц"}); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}
	txs := []domain.Transaction{
		{Amount: 1000, Category: "еда", Date: "2026-09-19"},
		{Amount: -5, Category: "еда", Date: "2026-09-19"},
		{Amount: 500, Category: "транспорт", Date: "2026-09-20"},
		{Amount: 100, Category: "", Date: "2026-09-20"},
		{Amount: 100, Category: "еда", Date: "bad-date"},
	}
	summary, err := svc.BulkImport(ctx, txs, 3)
	assert.NoError(t, err)
	assert.Equal(t, 2, summary.Accepted)
	assert.Equal(t, 3, summary.Rejected)
	assert.Len(t, summary.Errors, 3)
	assert.Equal(t, 1, summary.Errors[0].Index)
	assert.Equal(t, 3, summary.Errors[1].Index)
	assert.Equal(t, 4, summary.Errors[2].Index)
}

func TestService_BulkImport_Workers(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := newTestService()
	txs := make([]domain.Transaction, 50)
	for i := range txs {
		txs[i] = domain.Transaction{Amount: 10, Category: "разное", Date: "2026-09-19"}
	}
	summary, err := svc.BulkImport(ctx, txs, 8)
	assert.NoError(t, err)
	assert.Equal(t, 50, summary.Accepted)
	assert.Equal(t, 0, summary.Rejected)
}

func TestService_BulkImport_Cancelled(t *testing.T) {
	t.Parallel()
	svc := newTestService()
	_ = svc.AddTransaction(ctxFor("u1"), &domain.Transaction{Amount: 10, Category: "разное", Date: "2026-09-19"})
	ctx, cancel := context.WithCancel(ctxFor("u1"))
	cancel()
	txs := make([]domain.Transaction, 20)
	for i := range txs {
		txs[i] = domain.Transaction{Amount: 10, Category: "разное", Date: "2026-09-19"}
	}
	_, err := svc.BulkImport(ctx, txs, 4)
	assert.ErrorIs(t, err, context.Canceled)
}

func TestService_AddTransaction_Validation(t *testing.T) {
	t.Parallel()
	svc := newTestService()
	err := svc.AddTransaction(ctxFor("u1"), &domain.Transaction{Amount: -5, Category: "еда", Date: "2026-09-19"})
	assert.ErrorIs(t, err, domain.ErrNegativeAmount)
}

func TestService_Report(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := newTestService()
	_ = svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 5000, Period: "месяц"})
	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 1500.50, Category: "еда", Date: "2026-09-19"})
	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 500, Category: "еда", Date: "2026-09-20"})
	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 300, Category: "транспорт", Date: "2026-09-21"})

	report, err := svc.GetReportSummary(ctx, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Equal(t, 2300.50, report.Total)
	assert.Len(t, report.Categories, 2)

	byCat := map[string]CategoryReport{}
	for _, c := range report.Categories {
		byCat[c.Category] = c
	}
	assert.Equal(t, 2000.50, byCat["еда"].Spent)
	assert.Equal(t, 5000.0, byCat["еда"].Limit)
	assert.True(t, byCat["еда"].Percent > 40.0 && byCat["еда"].Percent < 40.1)
	assert.Equal(t, 300.0, byCat["транспорт"].Spent)
	assert.Equal(t, 0.0, byCat["транспорт"].Limit)

	_, err = svc.GetReportSummary(ctx, "2026-09-01", "baddate")
	assert.ErrorIs(t, err, domain.ErrInvalidDate)
}

func TestService_Report_Cancelled(t *testing.T) {
	t.Parallel()
	svc := newTestService()
	_ = svc.AddTransaction(ctxFor("u1"), &domain.Transaction{Amount: 100, Category: "еда", Date: "2026-09-19"})
	ctx, cancel := context.WithCancel(ctxFor("u1"))
	cancel()
	_, err := svc.GetReportSummary(ctx, "2026-09-01", "2026-09-30")
	assert.ErrorIs(t, err, context.Canceled)
}
