package service

import (
	"context"
	"time"

	"ledger/internal/domain"
)

type Service interface {
	SetBudget(ctx context.Context, b domain.Budget) error
	ListBudgets(ctx context.Context) ([]domain.Budget, error)
	AddTransaction(ctx context.Context, tx *domain.Transaction) error
	ListTransactions(ctx context.Context) ([]domain.Transaction, error)
	// считает суммы расходов по категориям за интервал [from, to] (конкурентно)
	// и возвращает map {"еда": 1234.56, ...}
	GetReportSummary(ctx context.Context, from, to string) (map[string]float64, error)
}

type Cache interface {
	// возвращает (nil, nil) при промахе
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
}
