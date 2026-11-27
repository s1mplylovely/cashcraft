package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"ledger/internal/domain"
)

// TTL кеша отчета
const reportCacheTTL = 30 * time.Second

// реализация Service
type ledgerService struct {
	budgets  domain.BudgetRepository
	expenses domain.ExpenseRepository
	cache    Cache // может быть nil (кеш выключен)
}

var _ Service = (*ledgerService)(nil)

// собирает сервис из репозиториев и (опционально) кеша
func New(budgets domain.BudgetRepository, expenses domain.ExpenseRepository, cache Cache) Service {
	return &ledgerService{budgets: budgets, expenses: expenses, cache: cache}
}

// валидирует и сохраняет бюджет
func (s *ledgerService) SetBudget(ctx context.Context, b domain.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	return s.budgets.Upsert(ctx, b)
}

// возвращает все бюджеты
func (s *ledgerService) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	return s.budgets.List(ctx)
}

// валидирует расход, проверяет бизнес-правило бюджета и добавляет запись
func (s *ledgerService) AddTransaction(ctx context.Context, tx *domain.Transaction) error {
	if err := tx.Validate(); err != nil {
		return err
	}

	// сумма по категории + новая транзакция не превышает лимит
	budget, found, err := s.budgets.GetByCategory(ctx, tx.Category)
	if err != nil {
		return err
	}
	if found {
		spent, err := s.expenses.SumByCategory(ctx, tx.Category)
		if err != nil {
			return err
		}
		if spent+tx.Amount > budget.Limit {
			return domain.ErrBudgetExceeded
		}
	}

	return s.expenses.Add(ctx, tx)
}

// возвращает все расходы
func (s *ledgerService) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	return s.expenses.List(ctx)
}

// конкурентно считает суммы расходов по категориям за интервал [from, to]
// и возвращает {категория: сумма}
func (s *ledgerService) GetReportSummary(ctx context.Context, from, to string) (map[string]float64, error) {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return nil, fmt.Errorf("%w: from=%q", domain.ErrInvalidDate, from)
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return nil, fmt.Errorf("%w: to=%q", domain.ErrInvalidDate, to)
	}

	key := fmt.Sprintf("report:summary:%s:%s", from, to)

	// cache hit?
	if s.cache != nil {
		if data, err := s.cache.Get(ctx, key); err == nil && data != nil {
			var cached map[string]float64
			if json.Unmarshal(data, &cached) == nil {
				log.Printf("Ledger: отчет %s — cache hit", key)
				return cached, nil
			}
		}
	}

	// список категорий за период
	categories, err := s.expenses.CategoriesBetween(ctx, from, to)
	if err != nil {
		return nil, err
	}

	// heartbeat на время расчета
	stopHeartbeat := startHeartbeat(ctx)
	defer stopHeartbeat()

	// по горутине на категорию; результаты - в индексированные срезы (без гонок)
	sums := make([]float64, len(categories))
	errs := make([]error, len(categories))
	var wg sync.WaitGroup
	for i, category := range categories {
		wg.Add(1)
		go func(i int, category string) {
			defer wg.Done()
			// обращение к БД использует ctx: отмена прерывает SQL
			sum, err := s.expenses.SumByCategoryBetween(ctx, category, from, to)
			sums[i] = sum
			errs[i] = err
		}(i, category)
	}
	wg.Wait()
	stopHeartbeat()

	// отмена/таймаут во время расчета
	if err := ctx.Err(); err != nil {
		log.Printf("Ledger: расчет отчета %s прерван по ctx: %v", key, err)
		return nil, err
	}
	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}

	// объединяем результаты в одном месте
	result := make(map[string]float64, len(categories))
	for i, category := range categories {
		result[category] = sums[i]
	}

	// cache set
	if s.cache != nil {
		if data, err := json.Marshal(result); err == nil {
			if err := s.cache.Set(ctx, key, data, reportCacheTTL); err == nil {
				log.Printf("Ledger: отчёт %s — cache miss → set (TTL %s)", key, reportCacheTTL)
			}
		}
	}
	return result, nil
}

// Запускает фоновую горутину, которая раз в ~400 мс пишет в лог короткое сообщение о том,
// что идет расчет. Горутина завершается по вызову stop() или по отмене ctx.
func startHeartbeat(ctx context.Context) (stop func()) {
	log.Printf("Ledger: heartbeat запущен")
	done := make(chan struct{})
	go func() {
		ticker := time.NewTicker(400 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				log.Printf("Ledger: heartbeat остановлен по ctx.Done(): %v", ctx.Err())
				return
			case <-done:
				log.Printf("Ledger: heartbeat остановлен вызовом stop()")
				return
			case <-ticker.C:
				log.Printf("Ledger: идет расчет отчета...")
			}
		}
	}()
	var once sync.Once
	// возвращает идемпотентную функцию остановки
	return func() { once.Do(func() { close(done) }) }
}
