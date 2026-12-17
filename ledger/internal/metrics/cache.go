// Счетчики кеша и их выдача в формате Prometheus без внешних зависимостей
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"

	"ledger/internal/service"
)

const (
	lookupsName = "ledger_cache_lookups_total"
	writesName  = "ledger_cache_writes_total"
)

type seriesKey struct {
	cache  string
	result string
}

// счетчики обращений к кешу; реализует service.CacheMetrics
type Cache struct {
	mu      sync.RWMutex
	lookups map[seriesKey]*atomic.Uint64
	writes  map[seriesKey]*atomic.Uint64
}

var _ service.CacheMetrics = (*Cache)(nil)

// создает счетчики; для перечисленных кешей все серии сразу видны с нулями
// (иначе rate() в Prometheus не увидит первый инкремент)
func NewCache(caches ...string) *Cache {
	c := &Cache{
		lookups: map[seriesKey]*atomic.Uint64{},
		writes:  map[seriesKey]*atomic.Uint64{},
	}
	for _, name := range caches {
		for _, r := range []string{service.LookupHit, service.LookupMiss, service.LookupError} {
			c.counter(c.lookups, name, r)
		}
		for _, r := range []string{service.WriteOK, service.WriteError} {
			c.counter(c.writes, name, r)
		}
	}
	return c
}

func (c *Cache) Lookup(cache, result string) { c.counter(c.lookups, cache, result).Add(1) }
func (c *Cache) Write(cache, result string)  { c.counter(c.writes, cache, result).Add(1) }

// текущие значения (для тестов и отладки)
func (c *Cache) Lookups(cache, result string) uint64 { return c.value(c.lookups, cache, result) }
func (c *Cache) Writes(cache, result string) uint64  { return c.value(c.writes, cache, result) }

func (c *Cache) counter(m map[seriesKey]*atomic.Uint64, cache, result string) *atomic.Uint64 {
	k := seriesKey{cache, result}
	c.mu.RLock()
	ctr, ok := m[k]
	c.mu.RUnlock()
	if ok {
		return ctr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctr, ok = m[k]; !ok {
		ctr = new(atomic.Uint64)
		m[k] = ctr
	}
	return ctr
}

func (c *Cache) value(m map[seriesKey]*atomic.Uint64, cache, result string) uint64 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if ctr, ok := m[seriesKey{cache, result}]; ok {
		return ctr.Load()
	}
	return 0
}

// пишет все счетчики в формате Prometheus
func (c *Cache) WriteTo(w io.Writer) (int64, error) {
	var n int64
	write := func(format string, args ...any) error {
		k, err := fmt.Fprintf(w, format, args...)
		n += int64(k)
		return err
	}
	families := []struct {
		name, help string
		m          map[seriesKey]*atomic.Uint64
	}{
		{lookupsName, "Cache reads by result: hit, miss, error (Redis error/timeout or undecodable value).", c.lookups},
		{writesName, "Cache writes by result: ok, error.", c.writes},
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, f := range families {
		if err := write("# HELP %s %s\n# TYPE %s counter\n", f.name, f.help, f.name); err != nil {
			return n, err
		}
		keys := make([]seriesKey, 0, len(f.m))
		for k := range f.m {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].cache != keys[j].cache {
				return keys[i].cache < keys[j].cache
			}
			return keys[i].result < keys[j].result
		})
		for _, k := range keys {
			if err := write("%s{cache=%q,result=%q} %d\n", f.name, k.cache, k.result, f.m[k].Load()); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// HTTP-обработчик для /metrics
func (c *Cache) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = c.WriteTo(w)
	})
}
