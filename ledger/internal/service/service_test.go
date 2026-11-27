package service

import (
	"context"
	"sync"
	"testing"

	"ledger/internal/assert"
	"ledger/internal/domain"
)

// in-memory фейки репозиториев (тест бизнес-логики без БД)
//
// BulkImport вызывает репозитории из нескольких воркеров, поэтому фейки должны
// быть потокобезопасны (реальные pg-репозитории безопасны за счет пула
// соединений). Защищаем состояние мьютексом.

type fakeBudgetRepo struct {
	mu sync.Mutex
	items map[string]domain.Budget
}

func newFakeBudgetRepo() *fakeBudgetRepo { return &fakeBudgetRepo{items: map[string]domain.Budget{}} }

func (r *fakeBudgetRepo) Upsert(_ context.Context, b domain.Budget) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[b.Category] = b
	return nil
}
func (r *fakeBudgetRepo) GetByCategory(_ context.Context, category string) (domain.Budget, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.items[category]
	return b, ok, nil
}
func (r *fakeBudgetRepo) List(_ context.Context) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Budget, 0, len(r.items))
	for _, b := range r.items {
		out = append(out, b)
	}
	return out, nil
}

type fakeExpenseRepo struct {
	mu sync.Mutex
	items []domain.Transaction
	nextID int
}

func newFakeExpenseRepo() *fakeExpenseRepo { return &fakeExpenseRepo{nextID: 1} }

func (r *fakeExpenseRepo) Add(_ context.Context, tx *domain.Transaction) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx.ID = r.nextID
	r.nextID++
	r.items = append(r.items, *tx)
	return nil
}
func (r *fakeExpenseRepo) List(_ context.Context) ([]domain.Transaction, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Transaction, len(r.items))
	copy(out, r.items)
	return out, nil
}
func (r *fakeExpenseRepo) SumByCategory(_ context.Context, category string) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum float64
	for _, tx := range r.items {
		if tx.Category == category {
			sum += tx.Amount
		}
	}
	return sum, nil
}
func (r *fakeExpenseRepo) CategoriesBetween(_ context.Context, from, to string) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for _, tx := range r.items {
		if tx.Date >= from && tx.Date <= to && !seen[tx.Category] {
			seen[tx.Category] = true
			out = append(out, tx.Category)
		}
	}
	return out, nil
}
func (r *fakeExpenseRepo) SumByCategoryBetween(_ context.Context, category, from, to string) (float64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var sum float64
	for _, tx := range r.items {
		if tx.Category == category && tx.Date >= from && tx.Date <= to {
			sum += tx.Amount
		}
	}
	return sum, nil
}

// тесты

// проверяет бизнес-правило бюджета на фейковых репозиториях
func TestService_BudgetRule(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)

	if err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 5000, Period: "месяц"}); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}

	t.Run("в пределах лимита", func(t *testing.T) {
		tx := domain.Transaction{Amount: 1500.50, Category: "еда", Date: "2026-09-19"}
		assert.NoError(t, svc.AddTransaction(ctx, &tx))
		assert.Equal(t, 1, tx.ID) // id записан репозиторием

		tx2 := domain.Transaction{Amount: 1000, Category: "еда", Date: "2026-09-20"}
		assert.NoError(t, svc.AddTransaction(ctx, &tx2))

		list, _ := svc.ListTransactions(ctx)
		assert.Len(t, list, 2)
	})

	t.Run("превышение лимита", func(t *testing.T) {
		tx := domain.Transaction{Amount: 4000, Category: "еда", Date: "2026-09-21"}
		err := svc.AddTransaction(ctx, &tx)
		assert.ErrorIs(t, err, domain.ErrBudgetExceeded)

		list, _ := svc.ListTransactions(ctx)
		assert.Len(t, list, 2) // не добавлена
	})

	t.Run("категория без бюджета не ограничена", func(t *testing.T) {
		tx := domain.Transaction{Amount: 100000, Category: "другое", Date: "2026-09-22"}
		assert.NoError(t, svc.AddTransaction(ctx, &tx))
	})
}

// проверяет, что сервис валидирует сущность до обращения к репозиториям
func TestService_AddTransaction_Validation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)

	err := svc.AddTransaction(ctx, &domain.Transaction{Amount: -5, Category: "еда", Date: "2026-09-19"})
	assert.ErrorIs(t, err, domain.ErrNegativeAmount)
}

// проверяет агрегацию отчета (кеш выключен, cache=nil)
func TestService_Report(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)

	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 1500.50, Category: "еда", Date: "2026-09-19"})
	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 500, Category: "еда", Date: "2026-09-20"})
	_ = svc.AddTransaction(ctx, &domain.Transaction{Amount: 300, Category: "транспорт", Date: "2026-09-21"})

	summary, err := svc.GetReportSummary(ctx, "2026-09-01", "2026-09-30")
	assert.NoError(t, err)
	assert.Len(t, summary, 2)
	assert.Equal(t, 2000.50, summary["еда"])
	assert.Equal(t, 300.0, summary["транспорт"])

	// невалидная дата
	_, err = svc.GetReportSummary(ctx, "2026-09-01", "baddate")
	assert.ErrorIs(t, err, domain.ErrInvalidDate)
}

// проверяет конкурентный импорт: успехи, отклонения и ошибки с индексами исходных элементов
func TestService_BulkImport(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
	if err := svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 3000, Period: "месяц"}); err != nil {
		t.Fatalf("SetBudget: %v", err)
	}

	txs := []domain.Transaction{
		{Amount: 1000, Category: "еда", Date: "2026-09-19"},     // 0: ok
		{Amount: -5, Category: "еда", Date: "2026-09-19"},       // 1: отрицательная сумма
		{Amount: 500, Category: "транспорт", Date: "2026-09-20"}, // 2: ok (без бюджета)
		{Amount: 100, Category: "", Date: "2026-09-20"},         // 3: пустая категория
		{Amount: 100, Category: "еда", Date: "bad-date"},        // 4: некорректная дата
	}

	summary, err := svc.BulkImport(ctx, txs, 3)
	assert.NoError(t, err)
	assert.Equal(t, 2, summary.Accepted)
	assert.Equal(t, 3, summary.Rejected)
	assert.Len(t, summary.Errors, 3)
	// ошибки отсортированы по индексу
	assert.Equal(t, 1, summary.Errors[0].Index)
	assert.Equal(t, 3, summary.Errors[1].Index)
	assert.Equal(t, 4, summary.Errors[2].Index)

	// принятые реально сохранены
	list, _ := svc.ListTransactions(ctx)
	assert.Len(t, list, 2)
}

// проверяет, что число воркеров не влияет на корректность (все элементы обработаны один раз)
func TestService_BulkImport_Workers(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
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

// проверяет, что при отмененном ctx импорт возвращает ошибку контекста и частичную (возможно пустую) сводку
func TestService_BulkImport_Cancelled(t *testing.T) {
	t.Parallel()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)

	txs := make([]domain.Transaction, 20)
	for i := range txs {
		txs[i] = domain.Transaction{Amount: 10, Category: "разное", Date: "2026-09-19"}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // отменяем заранее

	_, err := svc.BulkImport(ctx, txs, 4)
	assert.ErrorIs(t, err, context.Canceled)
}

// проверяет, что при отмененном ctx метод возвращает ошибку контекста (и не отдает результат)
func TestService_Report_Cancelled(t *testing.T) {
	t.Parallel()
	svc := New(newFakeBudgetRepo(), newFakeExpenseRepo(), nil)
	_ = svc.AddTransaction(context.Background(), &domain.Transaction{Amount: 100, Category: "еда", Date: "2026-09-19"})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // отменяем заранее

	_, err := svc.GetReportSummary(ctx, "2026-09-01", "2026-09-30")
	assert.ErrorIs(t, err, context.Canceled)
}
