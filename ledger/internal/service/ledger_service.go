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

// TTL записей кеша. Свежесть обеспечивает версия пользователя в ключе
// (после записи старые ключи больше не читаются), поэтому TTL только
// ограничивает память и правки данных в обход сервиса.
const (
	reportCacheTTL  = 10 * time.Minute
	budgetsCacheTTL = 10 * time.Minute
)

// бюджет времени на одну операцию с кешем по умолчанию: при зависшем Redis
// запрос теряет не больше этого времени на Get (и Set не делается), а затем
// идет в PostgreSQL — с запасом укладывается в таймаут Gateway (2 с)
const DefaultCacheOpTimeout = 150 * time.Millisecond

// Параметры пула воркеров пакетного импорта
const (
	defaultBulkWorkers = 4
	maxBulkWorkers     = 32
)

// реализация Service
type ledgerService struct {
	budgets  domain.BudgetRepository
	expenses domain.ExpenseRepository
	versions domain.VersionRepository
	tx       domain.TxManager

	cache          Cache // может быть nil (кеш выключен)
	metrics        CacheMetrics
	cacheOpTimeout time.Duration
}

var _ Service = (*ledgerService)(nil)

// собирает сервис из зависимостей
func New(d Deps) Service {
	s := &ledgerService{
		budgets:        d.Budgets,
		expenses:       d.Expenses,
		versions:       d.Versions,
		tx:             d.Tx,
		cache:          d.Cache,
		metrics:        d.Metrics,
		cacheOpTimeout: d.CacheOpTimeout,
	}
	if s.metrics == nil {
		s.metrics = noopMetrics{}
	}
	if s.cacheOpTimeout <= 0 {
		s.cacheOpTimeout = DefaultCacheOpTimeout
	}
	return s
}

type noopMetrics struct{}

func (noopMetrics) Lookup(string, string) {}
func (noopMetrics) Write(string, string)  {}

// ключи кеша: пользователь + версия его данных
func reportKey(uid string, version int64, from, to string) string {
	return fmt.Sprintf("report:summary:%s:v%d:%s:%s", uid, version, from, to)
}

func budgetsKey(uid string, version int64) string {
	return fmt.Sprintf("budgets:%s:v%d", uid, version)
}

// валидирует и сохраняет бюджет; версия пользователя растет в той же транзакции
func (s *ledgerService) SetBudget(ctx context.Context, b domain.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	uid := userctx.UserID(ctx)
	return s.tx.WithinTx(ctx, func(ctx context.Context) error {
		if err := s.budgets.Upsert(ctx, uid, b); err != nil {
			return err
		}
		_, err := s.versions.Bump(ctx, uid)
		return err
	})
}

// возвращает все бюджеты текущего пользователя (через кеш)
func (s *ledgerService) ListBudgets(ctx context.Context) ([]domain.Budget, error) {
	uid := userctx.UserID(ctx)
	if s.cache == nil {
		return s.budgets.List(ctx, uid)
	}

	version, err := s.versions.Get(ctx, uid)
	if err != nil {
		return nil, err
	}
	var cached []domain.Budget
	hit, cacheOK := s.cacheGet(ctx, CacheBudgets, budgetsKey(uid, version), &cached)
	if hit {
		return cached, nil
	}

	// список и версия из одного снимка: в кеш ляжет ровно то, что было на этой версии
	var list []domain.Budget
	err = s.tx.WithinSnapshot(ctx, func(ctx context.Context) error {
		v, err := s.versions.Get(ctx, uid)
		if err != nil {
			return err
		}
		version = v
		list, err = s.budgets.List(ctx, uid)
		return err
	})
	if err != nil {
		return nil, err
	}
	if cacheOK {
		s.cacheSet(ctx, CacheBudgets, budgetsKey(uid, version), list, budgetsCacheTTL)
	}
	return list, nil
}

// валидирует расход и атомарно проверяет лимит бюджета и добавляет запись
// (строка бюджета блокируется до коммита, поэтому конкурентные добавления в одну категорию
// не могут вместе превысить лимит)
func (s *ledgerService) AddTransaction(ctx context.Context, tx *domain.Transaction) error {
	if err := tx.Validate(); err != nil {
		return err
	}
	uid := userctx.UserID(ctx)

	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		budget, found, err := s.budgets.GetForUpdate(ctx, uid, tx.Category)
		if err != nil {
			return err
		}
		if found {
			// траты считаются в календарном периоде бюджета (месяц/год),
			// в который попадает дата самой транзакции
			from, to, err := budget.PeriodBounds(tx.Date)
			if err != nil {
				return err
			}
			spent, err := s.expenses.SumByCategoryBetween(ctx, uid, tx.Category, from, to)
			if err != nil {
				return err
			}
			if spent+tx.Amount > budget.Limit {
				return domain.ErrBudgetExceeded
			}
		}
		if err := s.expenses.Add(ctx, uid, tx); err != nil {
			return err
		}
		// порядок блокировок везде бюджет → версия
		_, err = s.versions.Bump(ctx, uid)
		return err
	})
	if err != nil {
		tx.ID = 0 // транзакция откатилась, id недействителен
	}
	return err
}

// возвращает все расходы текущего пользователя
func (s *ledgerService) ListTransactions(ctx context.Context) ([]domain.Transaction, error) {
	return s.expenses.List(ctx, userctx.UserID(ctx))
}

// данные отчета, прочитанные из одного снимка БД
type reportSnapshot struct {
	version int64
	budgets []domain.Budget
	sums    []domain.CategorySum
}

// считает траты по категориям за интервал [from, to] и выполнение бюджетов
// (все чтения выполняются в одной транзакции, поэтому отчет согласован)
func (s *ledgerService) GetReportSummary(ctx context.Context, from, to string) (Report, error) {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return Report{}, fmt.Errorf("%w: from=%q", domain.ErrInvalidDate, from)
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return Report{}, fmt.Errorf("%w: to=%q", domain.ErrInvalidDate, to)
	}
	uid := userctx.UserID(ctx)

	// Версия читается отдельным коротким запросом до похода в Redis
	cacheOK := s.cache != nil
	if cacheOK {
		version, err := s.versions.Get(ctx, uid)
		if err != nil {
			return Report{}, err
		}
		var cached Report
		hit, ok := s.cacheGet(ctx, CacheReport, reportKey(uid, version, from, to), &cached)
		if hit {
			return cached, nil
		}
		cacheOK = ok
	}

	stopHeartbeat := startHeartbeat(ctx)
	snap, err := s.readReportSnapshot(ctx, uid, from, to)
	stopHeartbeat()
	if err != nil {
		return Report{}, err
	}
	report := buildReport(snap)

	// версия снимка может быть новее прочитанной выше - кладем под версией снимка
	if cacheOK {
		s.cacheSet(ctx, CacheReport, reportKey(uid, snap.version, from, to), report, reportCacheTTL)
	}
	return report, nil
}

func (s *ledgerService) readReportSnapshot(ctx context.Context, uid, from, to string) (reportSnapshot, error) {
	var snap reportSnapshot
	err := s.tx.WithinSnapshot(ctx, func(ctx context.Context) error {
		var err error
		if snap.version, err = s.versions.Get(ctx, uid); err != nil {
			return err
		}
		if snap.budgets, err = s.budgets.List(ctx, uid); err != nil {
			return err
		}
		snap.sums, err = s.expenses.SumsByCategoryBetween(ctx, uid, from, to)
		return err
	})
	if err != nil {
		return reportSnapshot{}, err
	}
	return snap, nil
}

func buildReport(snap reportSnapshot) Report {
	limits := make(map[string]float64, len(snap.budgets))
	for _, b := range snap.budgets {
		limits[b.Category] = b.Limit
	}
	report := Report{Categories: make([]CategoryReport, 0, len(snap.sums))}
	for _, cs := range snap.sums {
		limit := limits[cs.Category]
		var percent float64
		if limit > 0 {
			percent = cs.Sum / limit * 100
		}
		report.Categories = append(report.Categories, CategoryReport{
			Category: cs.Category, Spent: cs.Sum, Limit: limit, Percent: percent,
		})
		report.Total += cs.Sum
	}
	sort.Slice(report.Categories, func(i, j int) bool {
		return report.Categories[i].Category < report.Categories[j].Category
	})
	return report
}

// читает значение из кеша в dst (hit — значение найдено и декодировано; ok=false - Redis
// недоступен/завис, и в этом запросе Set делать не стоит)
func (s *ledgerService) cacheGet(ctx context.Context, name, key string, dst any) (hit, ok bool) {
	cctx, cancel := context.WithTimeout(ctx, s.cacheOpTimeout)
	defer cancel()

	data, err := s.cache.Get(cctx, key)
	if err != nil {
		if ctx.Err() != nil {
			// запрос отменен/истек сам — это не сбой кеша
			return false, false
		}
		s.metrics.Lookup(name, LookupError)
		log.Printf("Ledger: кеш %s: ошибка чтения %s: %v", name, key, err)
		return false, false
	}
	if data == nil {
		s.metrics.Lookup(name, LookupMiss)
		return false, true
	}
	if err := json.Unmarshal(data, dst); err != nil {
		s.metrics.Lookup(name, LookupError)
		log.Printf("Ledger: кеш %s: битое значение %s: %v", name, key, err)
		return false, true // перезапишем корректным
	}
	s.metrics.Lookup(name, LookupHit)
	return true, true
}

// кладет значение в кеш; ошибки только считаются и логируются
func (s *ledgerService) cacheSet(ctx context.Context, name, key string, value any, ttl time.Duration) {
	data, err := json.Marshal(value)
	if err != nil {
		s.metrics.Write(name, WriteError)
		log.Printf("Ledger: кеш %s: ошибка кодирования %s: %v", name, key, err)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, s.cacheOpTimeout)
	defer cancel()
	if err := s.cache.Set(cctx, key, data, ttl); err != nil {
		if ctx.Err() != nil {
			return
		}
		s.metrics.Write(name, WriteError)
		log.Printf("Ledger: кеш %s: ошибка записи %s: %v", name, key, err)
		return
	}
	s.metrics.Write(name, WriteOK)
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
