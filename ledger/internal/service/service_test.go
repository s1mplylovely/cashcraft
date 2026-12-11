package service

import (
	"context"
	"sync"
	"testing"

	"ledger/internal/assert"
	"ledger/internal/domain"
	"ledger/internal/userctx"
)

// in-memory фейки репозиториев (тест бизнес-логики без БД)
//
// BulkImport вызывает репозитории из нескольких воркеров, поэтому фейки должны
// быть потокобезопасны (реальные pg-репозитории безопасны за счет пула соединений).

type fakeBudgetRepo struct {
	mu    sync.Mutex
	items map[string]map[string]domain.Budget // userID -> category -> budget
}

func newFakeBudgetRepo() *fakeBudgetRepo {
	return &fakeBudgetRepo{items: map[string]map[string]domain.Budget{}}
}

func (r *fakeBudgetRepo) Upsert(_ context.Context, userID string, b domain.Budget) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[userID] == nil {
		r.items[userID] = map[string]domain.Budget{}
	}
	r.items[userID][b.Category] = b
	return nil
}
func (r *fakeBudgetRepo) GetByCategory(_ context.Context, userID, category string) (domain.Budget, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.items[userID][category]
	return b, ok, nil
}
func (r *fakeBudgetRepo) List(_ context.Context, userID string) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Budget, 0, len(r.items[userID]))
	for _, b := range r.items[userID] {
		out = append(out, b)
	}
	return out, nil
}

type expRecord struct {
	userID string
	tx     domain.Transaction
}

type fakeExpenseRepo struct {
	mu     sync.Mutex
	items  []expRecord
	nextID int
}

func newFakeExpenseRepo() *fakeExpenseRepo { return &fakeExpenseRepo{nextID: 1} }

func (r *fakeExpenseRepo) Add(_ context.Context, userID string, tx *domain.Transaction) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx.ID = r.nextID
	r.nextID++
	r.items = append(r.items, expRecord{userID: userID, tx: *tx})
	return nil
}
func (r *fakeExpenseRepo) List(_ context.Context, userID string) ([]domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Transaction, 0)
	for _, rec := range r.items {
		if rec.userID == userID {
			out = append(out, rec.tx)
		}
	}
	return out, nil
}
func (r *fakeExpenseRepo) SumByCategory(_ context.Context, userID, category string) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum float64
	for _, rec := range r.items {
		if rec.userID == userID && rec.tx.Category == category {
			sum += rec.tx.Amount
		}
	}
	return sum, nil
}
func (r *fakeExpenseRepo) CategoriesBetween(_ context.Context, userID, from, to string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, rec := range r.items {
		if rec.userID == userID && rec.tx.Date >= from && rec.tx.Date <= to && !seen[rec.tx.Category] {
			seen[rec.tx.Category] = true
			out = append(out, rec.tx.Category)
		}
	}
	return out, nil
}
func (r *fakeExpenseRepo) SumByCategoryBetween(_ context.Context, userID, category, from, to string) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum float64
	for _, rec := range r.items {
		if rec.userID == userID && rec.tx.Category == category && rec.tx.Date >= from && rec.tx.Date <= to {
			sum += rec.tx.Amount
		}
	}
	return sum, nil
}

// возвращает контекст с идентификатором пользователя.\
func ctxFor(userID string) context.Context {
	return userctx.WithUserID(context.Background(), userID)
}

// проверяет бизнес-правило бюджета
func TestService_BudgetRule(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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

// проверяет, что данные разных пользователей не пересекаются
func TestService_UserIsolation(t *testing.T) {
	t.Parallel()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
	err := svc.AddTransaction(ctxFor("u1"), &domain.Transaction{Amount: -5, Category: "еда", Date: "2026-09-19"})
	assert.ErrorIs(t, err, domain.ErrNegativeAmount)
}

func TestService_Report(t *testing.T) {
	t.Parallel()
	ctx := ctxFor("u1")
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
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
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
	_ = svc.AddTransaction(ctxFor("u1"), &domain.Transaction{Amount: 100, Category: "еда", Date: "2026-09-19"})
	ctx, cancel := context.WithCancel(ctxFor("u1"))
	cancel()
	_, err := svc.GetReportSummary(ctx, "2026-09-01", "2026-09-30")
	assert.ErrorIs(t, err, context.Canceled)
}
