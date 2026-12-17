package service

import (
	"context"
	"time"

	"ledger/internal/domain"
)

// траты по категории и выполнение бюджета за период
type CategoryReport struct {
	Category string  `json:"category"`
	Spent    float64 `json:"spent"`
	Limit    float64 `json:"limit"`   // 0 — бюджета нет
	Percent  float64 `json:"percent"` // процент выполнения бюджета, 0 — лимита нет
}

// сводный отчет: категории и общий итог расходов
type Report struct {
	Total      float64          `json:"total"`
	Categories []CategoryReport `json:"categories"`
}

// ошибка импорта одного элемента с индексом исходного массива
type ImportError struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// сводка пакетного импорта транзакций
type ImportSummary struct {
	Accepted int           `json:"accepted"`
	Rejected int           `json:"rejected"`
	Errors   []ImportError `json:"errors"`
}

// контракт приложения, на который опирается Gateway
type Service interface {
	SetBudget(ctx context.Context, b domain.Budget) error
	ListBudgets(ctx context.Context) ([]domain.Budget, error)
	AddTransaction(ctx context.Context, tx *domain.Transaction) error
	ListTransactions(ctx context.Context) ([]domain.Transaction, error)
	// считает траты по категориям за интервал [from, to] и выполнение бюджетов;
	// все данные читаются из одного снимка БД, результат кешируется по версии пользователя
	GetReportSummary(ctx context.Context, from, to string) (Report, error)
	// конкурентно импортирует транзакции пулом из workers воркеров и возвращает сводку
	// (при отмене ctx возвращает частичную сводку и ctx.Err())
	BulkImport(ctx context.Context, txs []domain.Transaction, workers int) (ImportSummary, error)
}

type Cache interface {
	// возвращает (nil, nil) при промахе
	Get(ctx context.Context, key string) ([]byte, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
}

// результаты обращений к кешу для метрик
const (
	LookupHit   = "hit"
	LookupMiss  = "miss"
	LookupError = "error" // ошибка Redis или битое значение
	WriteOK     = "ok"
	WriteError  = "error"
)

// имена кешей (метка cache в метриках)
const (
	CacheReport  = "report"
	CacheBudgets = "budgets"
)

// порт метрик кеша; реализация — internal/metrics
type CacheMetrics interface {
	// чтение: result = LookupHit | LookupMiss | LookupError
	Lookup(cache, result string)
	// запись: result = WriteOK | WriteError
	Write(cache, result string)
}

// зависимости сервиса
type Deps struct {
	Budgets  domain.BudgetRepository
	Expenses domain.ExpenseRepository
	Versions domain.VersionRepository
	Tx       domain.TxManager

	Cache   Cache        // nil — кеш выключен
	Metrics CacheMetrics // nil — метрики не собираются
	// бюджет времени на одну операцию с кешем (Get или Set), включая
	// ожидание соединения и ретраи; 0 — DefaultCacheOpTimeout
	CacheOpTimeout time.Duration
}
