package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gateway/internal/assert"
	"ledger"
)

// in-memory реализация ledger.Service для HTTP-тестов
type fakeService struct {
	budgets map[string]ledger.Budget
	txs     []ledger.Transaction
	nextID  int
}

func newFakeService() *fakeService {
	return &fakeService{budgets: map[string]ledger.Budget{}, nextID: 1}
}

func (s *fakeService) SetBudget(_ context.Context, b ledger.Budget) error {
	if err := b.Validate(); err != nil {
		return err
	}
	s.budgets[b.Category] = b
	return nil
}

func (s *fakeService) ListBudgets(_ context.Context) ([]ledger.Budget, error) {
	out := make([]ledger.Budget, 0, len(s.budgets))
	for _, b := range s.budgets {
		out = append(out, b)
	}
	return out, nil
}

func (s *fakeService) AddTransaction(_ context.Context, tx *ledger.Transaction) error {
	if err := tx.Validate(); err != nil {
		return err
	}
	if b, ok := s.budgets[tx.Category]; ok {
		var spent float64
		for _, t := range s.txs {
			if t.Category == tx.Category {
				spent += t.Amount
			}
		}
		if spent+tx.Amount > b.Limit {
			return ledger.ErrBudgetExceeded
		}
	}
	tx.ID = s.nextID
	s.nextID++
	s.txs = append(s.txs, *tx)
	return nil
}

func (s *fakeService) ListTransactions(_ context.Context) ([]ledger.Transaction, error) {
	return s.txs, nil
}

func (s *fakeService) BulkImport(ctx context.Context, txs []ledger.Transaction, workers int) (ledger.ImportSummary, error) {
	summary := ledger.ImportSummary{Errors: []ledger.ImportError{}}
	for i := range txs {
		tx := txs[i]
		if err := s.AddTransaction(ctx, &tx); err != nil {
			summary.Rejected++
			summary.Errors = append(summary.Errors, ledger.ImportError{Index: i, Error: err.Error()})
		} else {
			summary.Accepted++
		}
	}
	return summary, nil
}

func (s *fakeService) GetReportSummary(_ context.Context, from, to string) (map[string]float64, error) {
	if _, err := time.Parse("2006-01-02", from); err != nil {
		return nil, ledger.ErrInvalidDate
	}
	if _, err := time.Parse("2006-01-02", to); err != nil {
		return nil, ledger.ErrInvalidDate
	}
	byCat := map[string]float64{}
	for _, t := range s.txs {
		if t.Date >= from && t.Date <= to {
			byCat[t.Category] += t.Amount
		}
	}
	return byCat, nil
}

// хелперы

func doRequest(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("не удалось распарсить тело ошибки %q: %v", rec.Body.String(), err)
	}
	return payload["error"]
}

const contentTypeJSON = "application/json; charset=utf-8"

func TestAPI_Budgets(t *testing.T) {
	t.Parallel()
	router := NewRouter(newFakeService())

	t.Run("ok", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/budgets",
			`{"category":"еда","limit":5000,"period":"месяц"}`)
		assert.Equal(t, http.StatusCreated, rec.Code)
		assert.Equal(t, contentTypeJSON, rec.Header().Get("Content-Type"))
		var b BudgetResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &b))
		assert.Equal(t, "еда", b.Category)
		assert.Equal(t, 5000.0, b.Limit)
	})

	t.Run("list", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodGet, "/api/budgets", "")
		assert.Equal(t, http.StatusOK, rec.Code)
		var list []BudgetResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
		assert.Len(t, list, 1)
	})

	t.Run("bad_empty_category", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/budgets",
			`{"category":"","limit":5000,"period":"месяц"}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.True(t, decodeError(t, rec) != "")
	})

	t.Run("bad_json", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/budgets", `{"limit":}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.True(t, strings.HasPrefix(decodeError(t, rec), "некорректный JSON"))
	})
}

func TestAPI_Transactions(t *testing.T) {
	t.Parallel()
	svc := newFakeService()
	_ = svc.SetBudget(context.Background(), ledger.Budget{Category: "еда", Limit: 5000, Period: "месяц"})
	router := NewRouter(svc)

	t.Run("ok", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions",
			`{"amount":1500.50,"category":"еда","description":"Пятёрочка","date":"2026-09-19"}`)
		assert.Equal(t, http.StatusCreated, rec.Code)
		var tx TransactionResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tx))
		assert.Equal(t, 1, tx.ID)
		assert.Equal(t, "2026-09-19", tx.Date)
	})

	t.Run("list", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodGet, "/api/transactions", "")
		assert.Equal(t, http.StatusOK, rec.Code)
		var list []TransactionResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &list))
		assert.Len(t, list, 1)
	})

	t.Run("exceeded", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions",
			`{"amount":4000,"category":"еда","description":"Ашан","date":"2026-09-21"}`)
		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Equal(t, "бюджет превышен", decodeError(t, rec))
	})

	t.Run("validation_400", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions",
			`{"amount":-5,"category":"еда","date":"2026-09-21"}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.True(t, decodeError(t, rec) != "")
	})

	t.Run("bad_json", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions", `{"amount":}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.True(t, strings.HasPrefix(decodeError(t, rec), "некорректный JSON"))
	})

	t.Run("report_summary", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodGet,
			"/api/reports/summary?from=2026-09-01&to=2026-09-30", "")
		assert.Equal(t, http.StatusOK, rec.Code)
		var summary map[string]float64
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
		assert.Len(t, summary, 1)
		assert.Equal(t, 1500.50, summary["еда"])
	})

	t.Run("report_bad_date", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodGet,
			"/api/reports/summary?from=2026-09-01&to=baddate", "")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

// проверяет пакетный импорт: 200 со сводкой даже при частичном отклонении, и 400 на некорректный JSON
func TestAPI_BulkTransactions(t *testing.T) {
	t.Parallel()
	svc := newFakeService()
	_ = svc.SetBudget(context.Background(), ledger.Budget{Category: "еда", Limit: 5000, Period: "месяц"})
	router := NewRouter(svc)

	t.Run("ok_partial", func(t *testing.T) {
		// 1 валидный, 1 превышение бюджета, 1 невалидная сумма
		body := `[
			{"amount":100,"category":"еда","date":"2026-09-22"},
			{"amount":9000,"category":"еда","date":"2026-09-22"},
			{"amount":-1,"category":"еда","date":"2026-09-22"}
		]`
		rec := doRequest(t, router, http.MethodPost, "/api/transactions/bulk?workers=2", body)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, contentTypeJSON, rec.Header().Get("Content-Type"))

		var summary ledger.ImportSummary
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
		assert.Equal(t, 1, summary.Accepted)
		assert.Equal(t, 2, summary.Rejected)
		assert.Len(t, summary.Errors, 2)
	})

	t.Run("bad_json", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions/bulk", `{"not":"array"}`)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
		assert.True(t, strings.HasPrefix(decodeError(t, rec), "некорректный JSON"))
	})
}

// проверяет, что медленный обработчик прерывается таймаутом и клиент получает 504 с JSON-описанием
func TestTimeoutMiddleware(t *testing.T) {
	t.Parallel()

	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(500 * time.Millisecond):
			writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
		case <-r.Context().Done():
			// ctx отменён таймаутом — просто выходим
		}
	})

	handler := TimeoutMiddleware(20 * time.Millisecond)(slow)
	rec := doRequest(t, handler, http.MethodGet, "/api/reports/summary", "")

	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
	assert.Equal(t, contentTypeJSON, rec.Header().Get("Content-Type"))
	assert.True(t, decodeError(t, rec) != "")
}

// проверяет, что быстрый обработчик отдает свой ответ
func TestTimeoutMiddleware_Fast(t *testing.T) {
	t.Parallel()

	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusCreated, map[string]string{"status": "ok"})
	})
	handler := TimeoutMiddleware(2 * time.Second)(ok)
	rec := doRequest(t, handler, http.MethodGet, "/x", "")

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, contentTypeJSON, rec.Header().Get("Content-Type"))
}
