package metrics

import (
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"ledger/internal/assert"
	"ledger/internal/service"
)

func TestCache_CountersAndExposition(t *testing.T) {
	m := NewCache(service.CacheReport, service.CacheBudgets)

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m.Lookup(service.CacheReport, service.LookupHit)
			m.Write(service.CacheBudgets, service.WriteError)
		}()
	}
	wg.Wait()
	m.Lookup(service.CacheReport, service.LookupMiss)

	assert.Equal(t, uint64(50), m.Lookups(service.CacheReport, service.LookupHit))
	assert.Equal(t, uint64(1), m.Lookups(service.CacheReport, service.LookupMiss))
	assert.Equal(t, uint64(50), m.Writes(service.CacheBudgets, service.WriteError))

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	out := string(body)

	for _, line := range []string{
		"# TYPE ledger_cache_lookups_total counter",
		`ledger_cache_lookups_total{cache="report",result="hit"} 50`,
		`ledger_cache_lookups_total{cache="report",result="miss"} 1`,
		// преинициализированные серии видны с нулем
		`ledger_cache_lookups_total{cache="budgets",result="error"} 0`,
		"# TYPE ledger_cache_writes_total counter",
		`ledger_cache_writes_total{cache="budgets",result="error"} 50`,
		`ledger_cache_writes_total{cache="report",result="ok"} 0`,
	} {
		assert.True(t, strings.Contains(out, line+"\n"))
	}
	assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain; version=0.0.4"))
}
