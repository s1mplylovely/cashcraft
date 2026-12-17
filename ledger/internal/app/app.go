// Слой сборки зависимостей
package app

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"net"
	"net/url"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"ledger/internal/cache"
	"ledger/internal/repository/pg"
	"ledger/internal/service"
)

// опция сборки
type Option func(*options)

type options struct {
	cacheMetrics service.CacheMetrics
}

// подключает счетчики кеша (их отдает наружу cmd/server на /metrics)
func WithCacheMetrics(m service.CacheMetrics) Option {
	return func(o *options) { o.cacheMetrics = m }
}

// New читает конфигурацию из окружения, открывает подключение к БД, собирает
// репозитории и сервис и возвращает:
// - готовый service.Service
// - closeFn для освобождения ресурсов (закрывает БД и, если есть, Redis)
// - ошибку (например, если не удалось подключиться к БД)
func New(ctx context.Context, opts ...Option) (service.Service, func() error, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	dsn := dsnFromEnv()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return nil, nil, fmt.Errorf("sql.Open: %w", err)
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, nil, fmt.Errorf("не удалось подключиться к PostgreSQL (%s): %w", safeDSN(dsn), err)
	}
	log.Printf("Ledger: подключение к PostgreSQL установлено (%s)", safeDSN(dsn))

	// Redis опционален, кеш выключается только явно (REDIS_ADDR=off)
	var (
		cacheAdapter service.Cache
		redisCache   *cache.RedisCache
	)
	if os.Getenv("REDIS_ADDR") == "off" {
		log.Printf("Ledger: кеширование отключено (REDIS_ADDR=off)")
	} else {
		cfg, err := cache.ConfigFromEnv()
		if err != nil {
			_ = db.Close()
			return nil, nil, fmt.Errorf("конфигурация Redis: %w", err)
		}
		redisCache = cache.New(cfg)
		cacheAdapter = redisCache
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = redisCache.Ping(pingCtx)
		cancel()
		if err != nil {
			log.Printf("Ledger: Redis недоступен (addr=%s): %v — работаем без кеша до восстановления", cfg.Addr, err)
		} else {
			log.Printf("Ledger: подключение к Redis установлено (addr=%s, db=%d, dial=%s, read=%s, write=%s, retries=%d)",
				cfg.Addr, cfg.DB, cfg.DialTimeout, cfg.ReadTimeout, cfg.WriteTimeout, cfg.MaxRetries)
		}
	}

	cacheOpTimeout := service.DefaultCacheOpTimeout
	if v := os.Getenv("CACHE_OP_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			_ = db.Close()
			return nil, nil, fmt.Errorf("CACHE_OP_TIMEOUT=%q: ожидается положительная длительность", v)
		}
		cacheOpTimeout = d
	}

	svc := service.New(service.Deps{
		Budgets:        pg.NewBudgetRepository(db),
		Expenses:       pg.NewExpenseRepository(db),
		Versions:       pg.NewVersionRepository(db),
		Tx:             pg.NewTxManager(db),
		Cache:          cacheAdapter,
		Metrics:        o.cacheMetrics,
		CacheOpTimeout: cacheOpTimeout,
	})

	closeFn := func() error {
		if redisCache != nil {
			_ = redisCache.Close()
		}
		return db.Close()
	}
	return svc, closeFn, nil
}

// формирует строку подключения
func dsnFromEnv() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	host := getenv("DB_HOST", "localhost")
	port := getenv("DB_PORT", "5432")
	user := getenv("DB_USER", "postgres")
	pass := getenv("DB_PASS", "postgres")
	name := getenv("DB_NAME", "cashapp")

	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, pass),
		Host:   net.JoinHostPort(host, port),
		Path:   "/" + name,
	}
	q := u.Query()
	q.Set("sslmode", "disable")
	u.RawQuery = q.Encode()
	return u.String()
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// прячет пароль для логов
func safeDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn
	}
	if _, hasPass := u.User.Password(); hasPass {
		u.User = url.UserPassword(u.User.Username(), "****")
	}
	return u.String()
}
