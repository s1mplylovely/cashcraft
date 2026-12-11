package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"gateway/internal/assert"
	authv1 "gateway/proto/auth/v1"
	ledgerv1 "gateway/proto/ledger/v1"
)

const testSecret = "test-secret"

func validToken(t *testing.T) string {
	t.Helper()
	claims := jwt.RegisteredClaims{Subject: "u@e.com", ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	s, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(testSecret))
	if err != nil {
		t.Fatalf("validToken: %v", err)
	}
	return s
}

// фейк Ledger-клиента

type fakeLedger struct {
	budgets map[string]*ledgerv1.Budget
	txs     []*ledgerv1.Transaction
	nextID  int64
}

func newFakeLedger() *fakeLedger {
	return &fakeLedger{budgets: map[string]*ledgerv1.Budget{}, nextID: 1}
}

func (c *fakeLedger) validateTx(r *ledgerv1.CreateTransactionRequest) error {
	switch {
	case r.GetAmount() == 0:
		return status.Error(codes.InvalidArgument, "сумма 0")
	case r.GetAmount() < 0:
		return status.Error(codes.InvalidArgument, "сумма отрицательная")
	case r.GetCategory() == "":
		return status.Error(codes.InvalidArgument, "пустая категория")
	}
	if _, err := time.Parse("2006-01-02", r.GetDate()); err != nil {
		return status.Error(codes.InvalidArgument, "дата")
	}
	return nil
}

func (c *fakeLedger) AddTransaction(_ context.Context, r *ledgerv1.CreateTransactionRequest, _ ...grpc.CallOption) (*ledgerv1.Transaction, error) {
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
	tx := &ledgerv1.Transaction{Id: c.nextID, Amount: r.GetAmount(), Category: r.GetCategory(), Description: r.GetDescription(), Date: r.GetDate()}
	c.nextID++
	c.txs = append(c.txs, tx)
	return tx, nil
}

func (c *fakeLedger) ListTransactions(_ context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListTransactionsResponse, error) {
	return &ledgerv1.ListTransactionsResponse{Transactions: c.txs}, nil
}

func (c *fakeLedger) SetBudget(_ context.Context, r *ledgerv1.CreateBudgetRequest, _ ...grpc.CallOption) (*ledgerv1.Budget, error) {
	if r.GetCategory() == "" {
		return nil, status.Error(codes.InvalidArgument, "пустая категория")
	}
	if r.GetLimit() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "лимит")
	}
	b := &ledgerv1.Budget{Category: r.GetCategory(), Limit: r.GetLimit(), Period: r.GetPeriod()}
	c.budgets[r.GetCategory()] = b
	return b, nil
}

func (c *fakeLedger) ListBudgets(_ context.Context, _ *emptypb.Empty, _ ...grpc.CallOption) (*ledgerv1.ListBudgetsResponse, error) {
	out := make([]*ledgerv1.Budget, 0, len(c.budgets))
	for _, b := range c.budgets {
		out = append(out, b)
	}
	return &ledgerv1.ListBudgetsResponse{Budgets: out}, nil
}

func (c *fakeLedger) GetReportSummary(_ context.Context, r *ledgerv1.ReportSummaryRequest, _ ...grpc.CallOption) (*ledgerv1.ReportSummaryResponse, error) {
	if _, err := time.Parse("2006-01-02", r.GetFrom()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "from")
	}
	if _, err := time.Parse("2006-01-02", r.GetTo()); err != nil {
		return nil, status.Error(codes.InvalidArgument, "to")
	}
	spent := map[string]float64{}
	for _, t := range c.txs {
		if t.GetDate() >= r.GetFrom() && t.GetDate() <= r.GetTo() {
			spent[t.GetCategory()] += t.GetAmount()
		}
	}
	resp := &ledgerv1.ReportSummaryResponse{}
	for cat, sp := range spent {
		cr := &ledgerv1.CategoryReport{Category: cat, Spent: sp}
		if b, ok := c.budgets[cat]; ok && b.GetLimit() > 0 {
			cr.Limit = b.GetLimit()
			cr.Percent = sp / b.GetLimit() * 100
		}
		resp.Categories = append(resp.Categories, cr)
		resp.Total += sp
	}
	return resp, nil
}

func (c *fakeLedger) BulkImport(ctx context.Context, r *ledgerv1.BulkImportRequest, _ ...grpc.CallOption) (*ledgerv1.BulkImportResponse, error) {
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

var _ ledgerv1.LedgerServiceClient = (*fakeLedger)(nil)

// фейк Auth-клиента

type fakeAuth struct{}

func (fakeAuth) Register(_ context.Context, r *authv1.RegisterRequest, _ ...grpc.CallOption) (*authv1.TokenResponse, error) {
	if len(r.GetPassword()) < 6 {
		return nil, status.Error(codes.InvalidArgument, "короткий пароль")
	}
	if r.GetEmail() == "exists@e.com" {
		return nil, status.Error(codes.AlreadyExists, "email занят")
	}
	return &authv1.TokenResponse{Token: "token-xyz"}, nil
}

func (fakeAuth) Login(_ context.Context, r *authv1.LoginRequest, _ ...grpc.CallOption) (*authv1.TokenResponse, error) {
	if r.GetPassword() == "wrong" {
		return nil, status.Error(codes.Unauthenticated, "неверные данные")
	}
	return &authv1.TokenResponse{Token: "token-xyz"}, nil
}

var _ authv1.AuthServiceClient = fakeAuth{}

// хелперы

func doReq(t *testing.T, router http.Handler, method, path, body, token string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var payload map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("тело %q: %v", rec.Body.String(), err)
	}
	return payload["error"]
}

const contentTypeJSON = "application/json; charset=utf-8"

func newRouter(t *testing.T) (http.Handler, *fakeLedger) {
	fl := newFakeLedger()
	return NewRouter(fl, fakeAuth{}, testSecret), fl
}

// JWT middleware

func TestAuth_JWTProtection(t *testing.T) {
	t.Parallel()
	router, _ := newRouter(t)

	t.Run("no_token_401", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/api/transactions", "", "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
	t.Run("bad_token_401", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/api/transactions", "", "garbage")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
	t.Run("valid_token_200", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/api/transactions", "", validToken(t))
		assert.Equal(t, http.StatusOK, rec.Code)
	})
	t.Run("ping_public", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/ping", "", "")
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestAuth_RegisterLogin(t *testing.T) {
	t.Parallel()
	router, _ := newRouter(t)

	t.Run("register_201", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/auth/register", `{"email":"a@e.com","password":"secret1"}`, "")
		assert.Equal(t, http.StatusCreated, rec.Code)
		var tr TokenResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tr))
		assert.True(t, tr.Token != "")
	})
	t.Run("register_exists_409", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/auth/register", `{"email":"exists@e.com","password":"secret1"}`, "")
		assert.Equal(t, http.StatusConflict, rec.Code)
	})
	t.Run("login_200", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/auth/login", `{"email":"a@e.com","password":"secret1"}`, "")
		assert.Equal(t, http.StatusOK, rec.Code)
	})
	t.Run("login_wrong_401", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/auth/login", `{"email":"a@e.com","password":"wrong"}`, "")
		assert.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}

func TestAPI_TransactionsAndBudgets(t *testing.T) {
	t.Parallel()
	router, fl := newRouter(t)
	tok := validToken(t)
	_, _ = fl.SetBudget(context.Background(), &ledgerv1.CreateBudgetRequest{Category: "еда", Limit: 5000, Period: "месяц"})

	t.Run("create_tx_201", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/api/transactions",
			`{"amount":1500.50,"category":"еда","description":"x","date":"2026-09-19"}`, tok)
		assert.Equal(t, http.StatusCreated, rec.Code)
		var tx TransactionResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &tx))
		assert.Equal(t, 1, tx.ID)
	})
	t.Run("exceeded_409", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/api/transactions",
			`{"amount":9000,"category":"еда","date":"2026-09-19"}`, tok)
		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Equal(t, "бюджет превышен", decodeError(t, rec))
	})
	t.Run("validation_400", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/api/transactions",
			`{"amount":-5,"category":"еда","date":"2026-09-19"}`, tok)
		assert.Equal(t, http.StatusBadRequest, rec.Code)
	})
	t.Run("budget_201", func(t *testing.T) {
		rec := doReq(t, router, http.MethodPost, "/api/budgets",
			`{"category":"транспорт","limit":3000,"period":"месяц"}`, tok)
		assert.Equal(t, http.StatusCreated, rec.Code)
	})
	t.Run("report", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/api/reports/summary?from=2026-09-01&to=2026-09-30", "", tok)
		assert.Equal(t, http.StatusOK, rec.Code)
		var rep ReportResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rep))
		assert.Equal(t, 1500.50, rep.Total)
		assert.Len(t, rep.Categories, 1)
		assert.Equal(t, "еда", rep.Categories[0].Category)
		assert.True(t, rep.Categories[0].Percent > 30.0 && rep.Categories[0].Percent < 30.1)
	})
}

func TestAPI_CSV(t *testing.T) {
	t.Parallel()
	router, fl := newRouter(t)
	tok := validToken(t)
	_, _ = fl.SetBudget(context.Background(), &ledgerv1.CreateBudgetRequest{Category: "еда", Limit: 100000, Period: "месяц"})

	t.Run("import", func(t *testing.T) {
		csvBody := "amount,category,description,date\n" +
			"100,еда,обед,2026-09-19\n" +
			"notanumber,еда,bad,2026-09-19\n" +
			"-5,еда,negative,2026-09-19\n"
		rec := doReq(t, router, http.MethodPost, "/api/transactions/import.csv", csvBody, tok)
		assert.Equal(t, http.StatusOK, rec.Code)
		var summary BulkSummaryResponse
		assert.NoError(t, json.Unmarshal(rec.Body.Bytes(), &summary))
		assert.Equal(t, 1, summary.Accepted) // только первая строка
		assert.Equal(t, 2, summary.Rejected) // parse-ошибка + отрицательная сумма
		assert.Len(t, summary.Errors, 2)
	})

	t.Run("export", func(t *testing.T) {
		rec := doReq(t, router, http.MethodGet, "/api/transactions/export.csv", "", tok)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.True(t, strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv"))
		assert.True(t, strings.Contains(rec.Body.String(), "id,amount,category,description,date"))
		assert.True(t, strings.Contains(rec.Body.String(), "еда"))
	})
}

// таймаут-middleware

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
	rec := doReq(t, handler, http.MethodGet, "/api/x", "", "")
	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
	assert.Equal(t, contentTypeJSON, rec.Header().Get("Content-Type"))
	assert.True(t, decodeError(t, rec) != "")
}
