// Интеграционные тесты кеша на реальном Redis в Docker (Testcontainers)
package cache_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"ledger/internal/assert"
	"ledger/internal/cache"
	"ledger/internal/domain"
	"ledger/internal/metrics"
	"ledger/internal/service"
	"ledger/internal/testfakes"
	"ledger/internal/userctx"
)

const redisImage = "redis:7-alpine"

// поднимает отдельный Redis на тест и возвращает его адрес и контейнер
func startRedis(t *testing.T) (string, testcontainers.Container) {
	t.Helper()
	if testing.Short() {
		t.Skip("пропуск в -short: нужен Docker")
	}
	testcontainers.SkipIfProviderIsNotHealthy(t)

	ctx := context.Background()
	ctr, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        redisImage,
			ExposedPorts: []string{"6379/tcp"},
			WaitingFor:   wait.ForListeningPort("6379/tcp").WithStartupTimeout(60 * time.Second),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("старт Redis: %v", err)
	}
	t.Cleanup(func() { _ = ctr.Terminate(context.Background()) })

	addr, err := ctr.PortEndpoint(ctx, "6379/tcp", "")
	if err != nil {
		t.Fatalf("адрес Redis: %v", err)
	}
	return addr, ctr
}

// адаптер с рабочими (короткими) таймаутами по умолчанию
func newCache(t *testing.T, addr string) *cache.RedisCache {
	t.Helper()
	cfg := cache.DefaultConfig()
	cfg.Addr = addr
	c := cache.New(cfg)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// служебный клиент для проверок: TTL, KEYS, CLIENT PAUSE
func adminClient(t *testing.T, addr string) *redis.Client {
	t.Helper()
	c := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = c.Close() })
	return c
}

type fixture struct {
	expenses *testfakes.ExpenseRepo
	metrics  *metrics.Cache
	svc      service.Service
}

func newService(c service.Cache) *fixture {
	f := &fixture{
		expenses: testfakes.NewExpenseRepo(),
		metrics:  metrics.NewCache(service.CacheReport, service.CacheBudgets),
	}
	f.svc = service.New(service.Deps{
		Budgets:  testfakes.NewBudgetRepo(),
		Expenses: f.expenses,
		Versions: testfakes.NewVersionRepo(),
		Tx:       &testfakes.TxManager{},
		Cache:    c,
		Metrics:  f.metrics,
	})
	return f
}

func ctxFor(uid string) context.Context { return userctx.WithUserID(context.Background(), uid) }

const from, to = "2026-09-01", "2026-09-30"

func addTx(t *testing.T, svc service.Service, ctx context.Context, amount float64, cat string) {
	t.Helper()
	assert.NoError(t, svc.AddTransaction(ctx, &domain.Transaction{Amount: amount, Category: cat, Date: "2026-09-10"}))
}

// адаптер

func TestRedisCache_HitMiss(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	c := newCache(t, addr)
	ctx := context.Background()

	data, err := c.Get(ctx, "nope")
	assert.NoError(t, err)
	assert.True(t, data == nil, "промах — (nil, nil)")

	assert.NoError(t, c.Set(ctx, "k", []byte("v"), time.Minute))
	data, err = c.Get(ctx, "k")
	assert.NoError(t, err)
	assert.Equal(t, "v", string(data))
}

func TestRedisCache_TTL(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	c := newCache(t, addr)
	admin := adminClient(t, addr)
	ctx := context.Background()

	assert.NoError(t, c.Set(ctx, "short", []byte("v"), time.Second))
	pttl, err := admin.PTTL(ctx, "short").Result()
	assert.NoError(t, err)
	assert.True(t, pttl > 0 && pttl <= time.Second, "PTTL", pttl)

	// ключ исчезает по истечении TTL
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := c.Get(ctx, "short")
		assert.NoError(t, err)
		if data == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ключ не истёк за 3s")
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// сервис поверх реального Redis

func TestService_Redis_HitMissAndInvalidation(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	f := newService(newCache(t, addr))
	admin := adminClient(t, addr)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")

	r, err := f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheReport, service.LookupMiss))
	assert.Equal(t, uint64(1), f.metrics.Writes(service.CacheReport, service.WriteOK))

	r, err = f.svc.GetReportSummary(ctx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 100.0, r.Total)
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheReport, service.LookupHit))
	assert.Equal(t, 1, f.expenses.ReportReads()) // второй раз БД не читалась

	// ключ содержит версию и живет с TTL
	keys, err := admin.Keys(context.Background(), "report:summary:u1:*").Result()
	assert.NoError(t, err)
	assert.Len(t, keys, 1)
	assert.True(t, strings.Contains(keys[0], ":v1:"), keys[0])
	ttl, _ := admin.TTL(context.Background(), keys[0]).Result()
	assert.True(t, ttl > 5*time.Minute, "TTL", ttl)

	// запись сразу видна в отчете
	addTx(t, f.svc, ctx, 50, "еда")
	r, _ = f.svc.GetReportSummary(ctx, from, to)
	assert.Equal(t, 150.0, r.Total)

	assert.NoError(t, f.svc.SetBudget(ctx, domain.Budget{Category: "еда", Limit: 1000, Period: "месяц"}))
	r, _ = f.svc.GetReportSummary(ctx, from, to)
	assert.Equal(t, 1000.0, r.Categories[0].Limit)

	_, err = f.svc.BulkImport(ctx, []domain.Transaction{{Amount: 5, Category: "такси", Date: "2026-09-11"}}, 1)
	assert.NoError(t, err)
	r, _ = f.svc.GetReportSummary(ctx, from, to)
	assert.Equal(t, 155.0, r.Total)

	// кеш бюджетов
	b, err := f.svc.ListBudgets(ctx)
	assert.NoError(t, err)
	assert.Len(t, b, 1)
	b, _ = f.svc.ListBudgets(ctx)
	assert.Len(t, b, 1)
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheBudgets, service.LookupHit))
}

func TestService_Redis_UserIsolation(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	f := newService(newCache(t, addr))
	admin := adminClient(t, addr)
	alice, bob := ctxFor("alice"), ctxFor("bob")
	addTx(t, f.svc, alice, 100, "еда")
	addTx(t, f.svc, bob, 7, "еда")

	ra, _ := f.svc.GetReportSummary(alice, from, to)
	rb, _ := f.svc.GetReportSummary(bob, from, to)
	assert.Equal(t, 100.0, ra.Total)
	assert.Equal(t, 7.0, rb.Total)

	// запись bob не трогает кеш alice
	addTx(t, f.svc, bob, 3, "еда")
	hits := f.metrics.Lookups(service.CacheReport, service.LookupHit)
	ra, _ = f.svc.GetReportSummary(alice, from, to)
	assert.Equal(t, 100.0, ra.Total)
	assert.Equal(t, hits+1, f.metrics.Lookups(service.CacheReport, service.LookupHit))
	rb, _ = f.svc.GetReportSummary(bob, from, to)
	assert.Equal(t, 10.0, rb.Total)

	aliceKeys, _ := admin.Keys(context.Background(), "report:summary:alice:*").Result()
	bobKeys, _ := admin.Keys(context.Background(), "report:summary:bob:*").Result()
	assert.Len(t, aliceKeys, 1)
	assert.Len(t, bobKeys, 2) // v1 (устарел, истечет по TTL) и v2
}

// Redis остановлен: сервис отвечает из БД быстро, ошибки видны в метриках
func TestService_Redis_Unavailable(t *testing.T) {
	t.Parallel()
	addr, ctr := startRedis(t)
	f := newService(newCache(t, addr))
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")
	_, err := f.svc.GetReportSummary(ctx, from, to) // прогрев пула соединений
	assert.NoError(t, err)

	assert.NoError(t, ctr.Terminate(context.Background()))

	addTx(t, f.svc, ctx, 1, "еда")
	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second) // как в Gateway
	defer cancel()
	start := time.Now()
	r, err := f.svc.GetReportSummary(reqCtx, from, to)
	assert.NoError(t, err)
	assert.Equal(t, 101.0, r.Total)
	assert.True(t, time.Since(start) < time.Second, "elapsed", time.Since(start))
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheReport, service.LookupError))

	_, err = f.svc.ListBudgets(reqCtx)
	assert.NoError(t, err)
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheBudgets, service.LookupError))
}

// Redis принимает соединения, но не отвечает
func TestService_Redis_Hung(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	f := newService(newCache(t, addr))
	admin := adminClient(t, addr)
	ctx := ctxFor("u1")
	addTx(t, f.svc, ctx, 100, "еда")
	_, err := f.svc.GetReportSummary(ctx, from, to) // соединение уже в пуле
	assert.NoError(t, err)
	addTx(t, f.svc, ctx, 1, "еда")

	// CLIENT PAUSE ALL приостанавливает обработку команд всех клиентов
	assert.NoError(t, admin.Do(context.Background(), "CLIENT", "PAUSE", "3000", "ALL").Err())

	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second) // как в Gateway
	defer cancel()
	start := time.Now()
	r, err := f.svc.GetReportSummary(reqCtx, from, to)
	elapsed := time.Since(start)
	assert.NoError(t, err)
	assert.Equal(t, 101.0, r.Total)
	// потеряли не больше бюджета на одну операцию кеша; Set не делался
	assert.True(t, elapsed < service.DefaultCacheOpTimeout+500*time.Millisecond, "elapsed", elapsed)
	assert.Equal(t, uint64(1), f.metrics.Lookups(service.CacheReport, service.LookupError))
	assert.Equal(t, uint64(1), f.metrics.Writes(service.CacheReport, service.WriteOK)) // только первый запрос
}

func TestRedisDefaults_HungRedisExceedsGatewayTimeout(t *testing.T) {
	t.Parallel()
	addr, _ := startRedis(t)
	legacy := redis.NewClient(&redis.Options{Addr: addr}) // только адрес
	t.Cleanup(func() { _ = legacy.Close() })
	admin := adminClient(t, addr)
	assert.NoError(t, legacy.Ping(context.Background()).Err())

	assert.NoError(t, admin.Do(context.Background(), "CLIENT", "PAUSE", "5000", "ALL").Err())

	reqCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	err := legacy.Get(reqCtx, "k").Err()
	elapsed := time.Since(start)
	assert.Error(t, err)
	// дедлайн ctx игнорируется при чтении из сокета: ждем ReadTimeout
	assert.True(t, elapsed >= 2*time.Second, "elapsed", elapsed)
}
