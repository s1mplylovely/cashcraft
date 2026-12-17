// Инфраструктурный адаптер кеша поверх Redis
package cache

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

// Настройки клиента
type Config struct {
	Addr     string
	Password string
	DB       int

	DialTimeout  time.Duration
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	PoolTimeout  time.Duration
	// число повторов после первой попытки (0 без повторов)
	MaxRetries int
}

// значения по умолчанию
func DefaultConfig() Config {
	return Config{
		Addr:         "localhost:6379",
		DialTimeout:  200 * time.Millisecond,
		ReadTimeout:  100 * time.Millisecond,
		WriteTimeout: 100 * time.Millisecond,
		PoolTimeout:  100 * time.Millisecond,
		MaxRetries:   1,
	}
}

// читает конфигурацию из окружения поверх DefaultConfig
func ConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()
	cfg.Addr = getenv("REDIS_ADDR", cfg.Addr)
	cfg.Password = os.Getenv("REDIS_PASSWORD")

	var errs []error
	if v := os.Getenv("REDIS_DB"); v != "" {
		n, err := strconv.Atoi(v)
		errs = append(errs, wrapEnv("REDIS_DB", err))
		cfg.DB = n
	}
	if v := os.Getenv("REDIS_MAX_RETRIES"); v != "" {
		n, err := strconv.Atoi(v)
		errs = append(errs, wrapEnv("REDIS_MAX_RETRIES", err))
		cfg.MaxRetries = n
	}
	for _, d := range []struct {
		env string
		dst *time.Duration
	}{
		{"REDIS_DIAL_TIMEOUT", &cfg.DialTimeout},
		{"REDIS_READ_TIMEOUT", &cfg.ReadTimeout},
		{"REDIS_WRITE_TIMEOUT", &cfg.WriteTimeout},
		{"REDIS_POOL_TIMEOUT", &cfg.PoolTimeout},
	} {
		if v := os.Getenv(d.env); v != "" {
			dur, err := time.ParseDuration(v)
			if err == nil && dur <= 0 {
				err = errors.New("должно быть > 0")
			}
			errs = append(errs, wrapEnv(d.env, err))
			if err == nil {
				*d.dst = dur
			}
		}
	}
	return cfg, errors.Join(errs...)
}

func wrapEnv(name string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", name, err)
}

// клиент Redis, реализующий порт кеша
type RedisCache struct {
	client *redis.Client
}

// создает клиент; соединения открываются лениво, поэтому New не ходит в сеть
func New(cfg Config) *RedisCache {
	maxRetries := cfg.MaxRetries
	if maxRetries == 0 {
		maxRetries = -1 // в go-redis -1 без повторов
	}
	client := redis.NewClient(&redis.Options{
		Addr:         cfg.Addr,
		DB:           cfg.DB,
		Password:     cfg.Password,
		DialTimeout:  cfg.DialTimeout,
		ReadTimeout:  cfg.ReadTimeout,
		WriteTimeout: cfg.WriteTimeout,
		PoolTimeout:  cfg.PoolTimeout,
		MaxRetries:   maxRetries,
		// без флага go-redis игнорирует дедлайн ctx при чтении/записи
		// в сокет и ждет ReadTimeout/WriteTimeout целиком
		ContextTimeoutEnabled: true,
	})
	return &RedisCache{client: client}
}

// проверяет доступность Redis
func (c *RedisCache) Ping(ctx context.Context) error {
	return c.client.Ping(ctx).Err()
}

// возвращает (nil, nil) при промахе кеша
func (c *RedisCache) Get(ctx context.Context, key string) ([]byte, error) {
	data, err := c.client.Get(ctx, key).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}

// кладет значение с TTL
func (c *RedisCache) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	return c.client.Set(ctx, key, value, ttl).Err()
}

// освобождает ресурсы клиента
func (c *RedisCache) Close() error {
	return c.client.Close()
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
