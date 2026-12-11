package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"ledger/internal/domain"
	"ledger/internal/userctx"
)

// TTL кеша отчета
const reportCacheTTL = 30 * time.Second

// Параметры пула воркеров пакетного импорта
const (
	defaultBulkWorkers = 4
	maxBulkWorkers     = 32
)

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

// валидирует и сохраняет бюджет (UPSERT через репозиторий)
func (s *ledgerService) SetBudget(ctx context.Context, b domain.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	return s.budgets.Upsert(ctx, userctx.UserID(ctx), b)
}

// возвращает все бюджеты текущего пользователя
func (s *ledgerService) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	return s.budgets.List(ctx, userctx.UserID(ctx))
}

// валидирует расход, проверяет бизнес-правило бюджета и добавляет запись
func (s *ledgerService) AddTransaction(ctx context.Context, tx *domain.Transaction) error {
	if err := tx.Validate(); err != nil {
		return err
	}
	uid := userctx.UserID(ctx)

	// сумма по категории + новая транзакция не превышает лимит
	budget, found, err := s.budgets.GetByCategory(ctx, uid, tx.Category)
	if err != nil {
		return err
	}
	if found {
		spent, err := s.expenses.SumByCategory(ctx, uid, tx.Category)
		if err != nil {
			return err
		}
		if spent+tx.Amount > budget.Limit {
			return domain.ErrBudgetExceeded
		}
	}

	return s.expenses.Add(ctx, uid, tx)
}

// возвращает все расходы текущего пользователя.
func (s *ledgerService) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	return s.expenses.List(ctx, userctx.UserID(ctx))
}

// конкурентно считает суммы расходов по категориям за интервал [from, to]
// и возвращает {категория: сумма}
func (s *ledgerService) GetReportSummary(ctx context.Context, from, to string) (Report, error) {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return Report{}, fmt.Errorf("%w: from=%q", domain.ErrInvalidDate, from)
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return Report{}, fmt.Errorf("%w: to=%q", domain.ErrInvalidDate, to)
	}

	uid := userctx.UserID(ctx)
	// ключ кеша включает пользователя — отчёты не пересекаются между пользователями
	key := fmt.Sprintf("report:summary:%s:%s:%s", uid, from, to)

	// cache hit?
	if s.cache != nil {
		if data, err := s.cache.Get(ctx, key); err == nil && data != nil {
			var cached Report
			if json.Unmarshal(data, &cached) == nil {
				log.Printf("Ledger: отчёт %s — cache hit", key)
				return cached, nil
			}
		}
	}

	// лимиты бюджетов по категориям (один раз, до конкурентного расчета)
	budgets, err := s.budgets.List(ctx, uid)
	if err != nil {
		return Report{}, err
	}
	limits := make(map[string]float64, len(budgets))
	for _, b := range budgets {
		limits[b.Category] = b.Limit
	}

	// категории с расходами за период
	categories, err := s.expenses.CategoriesBetween(ctx, uid, from, to)
	if err != nil {
		return Report{}, err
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
			sum, err := s.expenses.SumByCategoryBetween(ctx, uid, category, from, to)
			sums[i] = sum
			errs[i] = err
		}(i, category)
	}
	wg.Wait()
	stopHeartbeat()

	// отмена/таймаут во время расчета
	if err := ctx.Err(); err != nil {
		return Report{}, err
	}
	for _, e := range errs {
		if e != nil {
			return Report{}, e
		}
	}

	// объединяем в отчет в одном месте
	report := Report{Categories: make([]CategoryReport, 0, len(categories))}
	for i, category := range categories {
		spent := sums[i]
		limit := limits[category]
		var percent float64
		if limit > 0 {
			percent = spent / limit * 100
		}
		report.Categories = append(report.Categories, CategoryReport{
			Category: category, Spent: spent, Limit: limit, Percent: percent,
		})
		report.Total += spent
	}

	// cache set
	if s.cache != nil {
		if data, err := json.Marshal(report); err == nil {
			if err := s.cache.Set(ctx, key, data, reportCacheTTL); err == nil {
				log.Printf("Ledger: отчёт %s — cache miss → set (TTL %s)", key, reportCacheTTL)
			}
		}
	}
	return report, nil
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

// задание конвейера: индекс элемента и транзакция
type importJob struct {
	index int
	tx    domain.Transaction
}

// результат обработки одного задания
type importResult struct {
	index int
	err   error // nil — успех
}

// Конкурентно импортирует транзакции через конвейер на каналах
func (s *ledgerService) BulkImport(ctx context.Context, txs []domain.Transaction, workers int) (ImportSummary, error) {
	summary := ImportSummary{Errors: []ImportError{}}
	if len(txs) == 0 {
		return summary, nil
	}

	if workers < 1 {
		workers = defaultBulkWorkers
	}
	if workers > maxBulkWorkers {
		workers = maxBulkWorkers
	}
	if workers > len(txs) {
		workers = len(txs)
	}

	jobs := make(chan importJob)
	results := make(chan importResult)

	// продюсер построчно отправляет задания, затем закрывает jobs
	go func() {
		defer close(jobs)
		for i := range txs {
			select {
			case <-ctx.Done():
				return
			case jobs <- importJob{index: i, tx: txs[i]}:
			}
		}
	}()

	// пул из workers читает jobs, валидирует, сохраняет транзакцию
	// и шлет результат в канал results
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				// ранний выход при отмене/таймауте
				select {
				case <-ctx.Done():
					return
				default:
				}

				tx := job.tx // копия: воркеры не делят общий элемент
				err := s.AddTransaction(ctx, &tx)

				select {
				case results <- importResult{index: job.index, err: err}:
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	// закрываем results после завершения всех воркеров
	go func() {
		wg.Wait()
		close(results)
	}()

	// коллектор - единственный писатель сводки → срез ошибок пополняется без гонок,
	// счетчики — atomic.Int64
	var accepted, rejected atomic.Int64
	done := make(chan struct{})
	go func() {
		defer close(done)
		for r := range results {
			if r.err == nil {
				accepted.Add(1)
			} else {
				rejected.Add(1)
				summary.Errors = append(summary.Errors, ImportError{Index: r.index, Error: r.err.Error()})
			}
		}
	}()
	<-done

	summary.Accepted = int(accepted.Load())
	summary.Rejected = int(rejected.Load())
	// детерминированный порядок ошибок (обработка конкурентная)
	sort.Slice(summary.Errors, func(i, j int) bool {
		return summary.Errors[i].Index < summary.Errors[j].Index
	})

	// воркеры проверяют ctx.Done() и прекращают работупри отмене/таймауте;
	// тогда метод возвращает частичную сводку и ctx.Err()
	if err := ctx.Err(); err != nil {
		return summary, err
	}
	return summary, nil
}
