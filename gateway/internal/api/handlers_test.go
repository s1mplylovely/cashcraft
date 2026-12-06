package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"gateway/internal/assert"
	ledgerv1 "gateway/proto/ledger/v1"
)

// in-memory реализация ledgerv1.LedgerServiceClient для HTTP-тестов
type fakeClient struct {
	budgets map[string]*ledgerv1.Budget
	txs     []*ledgerv1.Transaction
	nextID  int64
}

func newFakeClient() *fakeClient {
	return &fakeClient{budgets: map[string]*ledgerv1.Budget{}, nextID: 1}
}

func (c *fakeClient) validateTx(r *ledgerv1.CreateTransactionRequest) error {
	switch {
	case r.GetAmount() == 0:
		return status.Error(codes.InvalidArgument, "сумма транзакции не может быть 0")
	case r.GetAmount() < 0:
		return status.Error(codes.InvalidArgument, "сумма транзакции не может быть отрицательной")
	case r.GetCategory() == "":
		return status.Error(codes.InvalidArgument, "категория не может быть пустой")
	}
	if _, err := time.Parse("2006-01-02", r.GetDate()); err != nil {
		return status.Error(codes.InvalidArgument, "некорректный формат даты")
	}
	return nil
}

func (c *fakeClient) AddTransaction(_ context.Context, r *ledgerv1.CreateTransactionRequest, _ ...grpc.CallOption) (*ledgerv1.Transaction, error) {
	if err := c.validateTx(r); err != nil {
		return nil, err
	}
	if b, ok := c.budgets[r.GetCategory()]; ok {
		var spent float64
		for _, t := range c.txs {
			if t.GetCategory() == r.GetCategory() {
				spent += t.GetAmount()
			}
		}
		if spent+r.GetAmount() > b.GetLimit() {
			return nil, status.Error(codes.FailedPrecondition, "budget exceeded")
		}
	}
	tx := &ledgerv1.Transaction{
		Id: c.nextID, Amount: r.GetAmount(), Category: r.GetCategory(),
		Description: r.GetDescription(), Date: r.GetDate(),
	}
	c.nextID++
	c.txs = append(c.txs, tx)
	return tx, nil
}

func (c *fakeClient) ListTransactions(_ context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error) {
	return &ledgerv1.ListTransactionsResponse{Transactions: c.txs}, nil
}

func (c *fakeClient) SetBudget(_ context.Context, r *ledgerv1.CreateBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.Budget, error) {
	if r.GetCategory() == "" {
		return nil, status.Error(codes.InvalidArgument, "категория не может быть пустой")
	}
	if r.GetLimit() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "лимит бюджета должен быть положительным")
	}
	b := &ledgerv1.Budget{Category: r.GetCategory(), Limit: r.GetLimit(), Period: r.GetPeriod()}
	c.budgets[r.GetCategory()] = b
	return b, nil
}

func (c *fakeClient) ListBudgets(_ context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error) {
	out := make([]*ledgerv1.Budget, 0, len(c.budgets))
	for _, b := range c.budgets {
		out = append(out, b)
	}
	return &ledgerv1.ListBudgetsResponse{Budgets: out}, nil
}

func (c *fakeClient) GetReportSummary(_ context.Context, r *ledgerv1.ReportSummaryRequest, _ ...grpc.CallOption) (*ledgerv1.ReportSummaryResponse, error) {
	if _, err := time.Parse("2006-01-02", r.GetFrom()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "некорректная дата from")
	}
	if _, err := time.Parse("2006-01-02", r.GetTo()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "некорректная дата to")
	}
	totals := map[string]float64{}
	for _, t := range c.txs {
		if t.GetDate() >= r.GetFrom() && t.GetDate() <= r.GetTo() {
			totals[t.GetCategory()] += t.GetAmount()
		}
	}
	return &ledgerv1.ReportSummaryResponse{Totals: totals}, nil
}

func (c *fakeClient) BulkImport(ctx context.Context, r *ledgerv1.BulkImportRequest, _ ...grpc.CallOption) (*ledgerv1.BulkImportResponse, error) {
	resp := &ledgerv1.BulkImportResponse{}
	for i, req := range r.GetTransactions() {
		if _, err := c.AddTransaction(ctx, req); err != nil {
			resp.Rejected++
			st, _ := status.FromError(err)
			resp.Errors = append(resp.Errors, &ledgerv1.ImportError{Index: int32(i), Error: st.Message()})
		} else {
			resp.Accepted++
		}
	}
	return resp, nil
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
	router := NewRouter(newFakeClient())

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
	client := newFakeClient()
	_, _ = client.SetBudget(context.Background(), &ledgerv1.CreateBudgetRequest{Category: "еда", Limit: 5000, Period: "месяц"})
	router := NewRouter(client)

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

	t.Run("exceeded_409", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodPost, "/api/transactions",
			`{"amount":4000,"category":"еда","date":"2026-09-21"}`)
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
		assert.Equal(t, 1500.50, summary["еда"])
	})

	t.Run("report_bad_date", func(t *testing.T) {
		rec := doRequest(t, router, http.MethodGet,
			"/api/reports/summary?from=2026-09-01&to=baddate", "")
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
}

func TestAPI_BulkTransactions(t *testing.T) {
	t.Parallel()
	client := newFakeClient()
	_, _ = client.SetBudget(context.Background(), &ledgerv1.CreateBudgetRequest{Category: "еда", Limit: 5000, Period: "месяц"})
	router := NewRouter(client)

	t.Run("ok_partial", func(t *testing.T) {
		body := `[
			{"amount":100,"category":"еда","date":"2026-09-22"},
			{"amount":9000,"category":"еда","date":"2026-09-22"},
			{"amount":-1,"category":"еда","date":"2026-09-22"}
		]`
		rec := doRequest(t, router, http.MethodPost, "/api/transactions/bulk?workers=2", body)
		assert.Equal(t, http.StatusOK, rec.Code)
		var summary BulkSummaryResponse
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
}

// гарантируем на этапе компиляции, что фейк удовлетворяет интерфейсу клиента
var _ ledgerv1.LedgerServiceClient = (*fakeClient)(nil)
