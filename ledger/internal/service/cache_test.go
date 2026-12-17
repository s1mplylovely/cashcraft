package service

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"ledger/internal/assert"
	"ledger/internal/domain"
)

// in-memory кеш с возможностью сломать или «подвесить» операции
type memCache struct {
	mu      sync.Mutex
	data    map[string][]byte
	ttls    map[string]time.Duration
	getErr  error
	setErr  error
	hang    bool // Get/Set блокируются до отмены ctx
	getCall int
}

func newMemCache() *memCache {
	return &memCache{data: map[string][]byte{}, ttls: map[string]time.Duration{}}
}

func (c *memCache) Get(ctx context.Context, key string) ([]byte, error) {
	c.mu.Lock()
	c.getCall++
	hang, err := c.hang, c.getErr
	c.mu.Unlock()
	if hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.data[key], nil
}

func (c *memCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	c.mu.Lock()
	hang, err := c.hang, c.setErr
	c.mu.Unlock()
	if hang {
		<-ctx.Done()
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[key] = value
	c.ttls[key] = ttl
	return nil
}

func (c *memCache) keys(prefix string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for k := range c.data {
		if strings.HasPrefix(k, prefix) {
			out = append(out, k)
		}
	}
	return out
}

// счетчики метрик для проверок
type countingMetrics struct {
	mu sync.Mutex
	n  map[string]int // "lookup:report:hit" -> count
}

func newCountingMetrics() *countingMetrics { return &countingMetrics{n: map[string]int{}} }

func (m *countingMetrics) Lookup(cache, result string) { m.inc("lookup:" + cache + ":" + result) }
func (m *countingMetrics) Write(cache, result string)  { m.inc("write:" + cache + ":" + result) }
func (m *countingMetrics) inc(k string) {
	m.mu.Lock()
	m.n[k]++
	m.mu.Unlock()
}
func (m *countingMetrics) get(k string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n[k]
}

const from, to = "2026-09-01", "2026-09-30"

func addTx(t *testing.T, svc Service, ctx context.Context, amount float64, cat string) {
	t.Helper()
	assert.NoError(t, svc.AddTransaction(ctx, &domain.Transaction{Amount: amount, Category: cat, Date: "2026-09-10"}))
}

func TestCache_ReportHitMiss(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	r1, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 1, f.expenses.ReportReads())
	assert.Equal(t, 1, m.get("lookup:report:miss"))
	assert.Equal(t, 1, m.get("write:report:ok"))
	assert.Equal(t, reportCacheTTL, cache.ttls[reportKey("u1", 1, from, to)])

	r2, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 1, f.expenses.ReportReads()) // из кеша, БД не читалась
	assert.Equal(t, 1, m.get("lookup:report:hit"))
	assert.Equal(t, r1.Total, r2.Total)
}

// после каждой записи отчет сразу актуален
func TestCache_ReportInvalidation(t *testing.T) {
	t.Parallel()
	f := newFixture(newMemCache(), nil)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	report := func() Report {
		r, err := f.svc.GetReportSummary(ctx, from, to)
		assert.NoError(t, err)
		return r
	}
	assert.Equal(t, 100.0, report().Total)

	addTx(t, f.svc, ctx, 50, "еда")
	assert.Equal(t, 150.0, report().Total)

	assert.NoError(t, f.svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 300, Period: "месяц"}))
	assert.Equal(t, 300.0, report().Categories[0].Limit)

	_, err := f.svc.BulkImport(ctx, []domain.Transaction{
		{Amount: 10, Category: "такси", Date: "2026-09-11"},
		{Amount: 20, Category: "такси", Date: "2026-09-12"},
	}, 2)
	assert.NoError(t, err)
	r := report()
	assert.Equal(t, 180.0, r.Total)
	assert.Len(t, r.Categories, 2)

	// отклоненная запись (превышение лимита) версию не меняет — кеш остается валидным
	reads := f.expenses.ReportReads()
	err = f.svc.AddTransaction(ctx, &domain.Transaction{Amount: 1000, Category: "еда", Date: "2026-09-13"})
	assert.ErrorIs(t, err, domain.ErrBudgetExceeded)
	report()
	assert.Equal(t, reads, f.expenses.ReportReads())
}

func TestCache_ListBudgets(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	assert.NoError(t, f.svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 100, Period: "месяц"}))

	l1, err := f.svc.ListBudgets(ctx)
	assert.NoError(t, err)
	assert.Len(t, l1, 1)
	l2, _ := f.svc.ListBudgets(ctx)
	assert.Len(t, l2, 1)
	assert.Equal(t, 1, m.get("lookup:budgets:miss"))
	assert.Equal(t, 1, m.get("lookup:budgets:hit"))
	assert.Equal(t, budgetsCacheTTL, cache.ttls[budgetsKey("u1", 1)])

	assert.NoError(t, f.svc.SetBudget(ctx, domain.Budget{Category: "такси", Limit: 50, Period: "месяц"}))
	l3, _ := f.svc.ListBudgets(ctx)
	assert.Len(t, l3, 2) // новая версия — новый ключ
}

// запись одного пользователя не сбрасывает кеш другого
func TestCache_UserIsolation(t *testing.T) {
	t.Parallel()
	cache := newMemCache()
	f := newFixture(cache, nil)
	alice, bob := ctxFor("alice"), ctxFor("bob")
	addTx(t, f.svc, alice, 100, "еда")
	addTx(t, f.svc, bob, 7, "еда")

	ra, _ := f.svc.GetReportSummary(alice, from, to)
	rb, _ := f.svc.GetReportSummary(bob, from, to)
	assert.Equal(t, 100.0, ra.Total)
	assert.Equal(t, 7.0, rb.Total)

	reads := f.expenses.ReportReads()
	addTx(t, f.svc, bob, 3, "еда")
	ra2, _ := f.svc.GetReportSummary(alice, from, to)
	assert.Equal(t, 100.0, ra2.Total)
	assert.Equal(t, reads, f.expenses.ReportReads()) // alice — из кеша
	rb2, _ := f.svc.GetReportSummary(bob, from, to)
	assert.Equal(t, 10.0, rb2.Total)
	assert.Len(t, cache.keys("report:summary:alice:"), 1)
}

func TestCache_GetErrorFallsBackToDB(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	cache.getErr = errors.New("connection refused")
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	r, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.Equal(t, 1, m.get("lookup:report:error"))
	// раз чтение сломано, Set не делается
	assert.Equal(t, 0, m.get("write:report:ok")+m.get("write:report:error"))
}

func TestCache_SetErrorCounted(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	cache.setErr = errors.New("OOM command not allowed")
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	r, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.Equal(t, 1, m.get("write:report:error"))
}

func TestCache_CorruptedValue(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")
	cache.data[reportKey("u1", 1, from, to)] = []byte("{not json")

	r, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.Equal(t, 1, m.get("lookup:report:error"))
	assert.Equal(t, 1, m.get("write:report:ok")) // перезаписано корректным значением
}

// зависший кеш стоит запросу не больше CacheOpTimeout
func TestCache_HangingCacheBounded(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	cache.hang = true
	f := newFixture(cache, m)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second) // как в Gateway
	defer cancel()
	start := time.Now()
	r, err := f.svc.GetReportSummary(reqCtx, from, to)
	elapsed := time.Since(start)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.True(t, elapsed < DefaultCacheOpTimeout+300*time.Millisecond, "elapsed", elapsed)
	assert.Equal(t, 1, m.get("lookup:report:error"))

	start = time.Now()
	_, err = f.svc.ListBudgets(reqCtx)
	assert.NoError(t, err)
	assert.True(t, time.Since(start) < DefaultCacheOpTimeout+300*time.Millisecond)
}

// отмена запроса клиентом - не сбой кеша
func TestCache_CancelledRequestNotCountedAsError(t *testing.T) {
	t.Parallel()
	cache, m := newMemCache(), newCountingMetrics()
	cache.hang = true
	f := newFixture(cache, m)
	ctx, cancel := context.WithTimeout(ctxFor("u1"), 20*time.Millisecond)
	defer cancel()
	_, err := f.svc.GetReportSummary(ctx, from, to)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, 0, m.get("lookup:report:error"))
}
