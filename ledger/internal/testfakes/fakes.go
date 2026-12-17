// In-memory реализации контрактов domain для тестов без БД
package testfakes

import (
	"context"
	"sort"
	"sync"

	"ledger/internal/domain"
)

var (
	_ domain.BudgetRepository  = (*BudgetRepo)(nil)
	_ domain.ExpenseRepository = (*ExpenseRepo)(nil)
	_ domain.VersionRepository = (*VersionRepo)(nil)
	_ domain.TxManager         = (*TxManager)(nil)
)

type BudgetRepo struct {
	mu    sync.Mutex
	items map[string]map[string]domain.Budget // userID -> category -> budget
}

func NewBudgetRepo() *BudgetRepo {
	return &BudgetRepo{items: map[string]map[string]domain.Budget{}}
}

func (r *BudgetRepo) Upsert(_ context.Context, userID string, b domain.Budget) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.items[userID] == nil {
		r.items[userID] = map[string]domain.Budget{}
	}
	r.items[userID][b.Category] = b
	return nil
}
func (r *BudgetRepo) GetForUpdate(_ context.Context, userID, category string) (domain.Budget, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.items[userID][category]
	return b, ok, nil
}
func (r *BudgetRepo) List(_ context.Context, userID string) ([]domain.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]domain.Budget, 0, len(r.items[userID]))
	for _, b := range r.items[userID] {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Category < out[j].Category })
	return out, nil
}

type expRecord struct {
	userID string
	tx     domain.Transaction
}

type ExpenseRepo struct {
	mu          sync.Mutex
	items       []expRecord
	nextID      int
	reportReads int
}

func NewExpenseRepo() *ExpenseRepo { return &ExpenseRepo{nextID: 1} }

func (r *ExpenseRepo) Add(_ context.Context, userID string, tx *domain.Transaction) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	tx.ID = r.nextID
	r.nextID++
	r.items = append(r.items, expRecord{userID: userID, tx: *tx})
	return nil
}
func (r *ExpenseRepo) List(_ context.Context, userID string) ([]domain.Transaction, error) {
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
func (r *ExpenseRepo) SumByCategoryBetween(_ context.Context, userID, category, from, to string) (float64, error) {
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
func (r *ExpenseRepo) SumsByCategoryBetween(_ context.Context, userID, from, to string) ([]domain.CategorySum, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reportReads++
	idx := map[string]int{}
	var out []domain.CategorySum
	for _, rec := range r.items {
		if rec.userID != userID || rec.tx.Date < from || rec.tx.Date > to {
			continue
		}
		i, ok := idx[rec.tx.Category]
		if !ok {
			i = len(out)
			idx[rec.tx.Category] = i
			out = append(out, domain.CategorySum{Category: rec.tx.Category})
		}
		out[i].Sum += rec.tx.Amount
	}
	return out, nil
}

// счетчик чтений для отчета: по нему тесты кеша отличают hit от miss
func (r *ExpenseRepo) ReportReads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.reportReads
}

type VersionRepo struct {
	mu sync.Mutex
	v  map[string]int64
}

func NewVersionRepo() *VersionRepo { return &VersionRepo{v: map[string]int64{}} }

func (r *VersionRepo) Get(_ context.Context, userID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.v[userID], nil
}
func (r *VersionRepo) Bump(_ context.Context, userID string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.v[userID]++
	return r.v[userID], nil
}

// фейковый TxManager: транзакции выполняются строго по одной (как если бы
// все блокировки были взяты), отмененный ctx — ошибка, как у BeginTx
type TxManager struct {
	mu sync.Mutex
}

func (m *TxManager) WithinTx(ctx context.Context, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return fn(ctx)
}
func (m *TxManager) WithinSnapshot(ctx context.Context, fn func(context.Context) error) error {
	return m.WithinTx(ctx, fn)
}
