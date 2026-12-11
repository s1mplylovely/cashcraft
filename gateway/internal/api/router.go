package api

import (
	"net/http"

	authv1 "gateway/proto/auth/v1"
	ledgerv1 "gateway/proto/ledger/v1"
)

// собирает маршрутизатор
func NewRouter(ledger ledgerv1.LedgerServiceClient, auth authv1.AuthServiceClient, jwtSecret string) http.Handler {
	h := NewHandlers(ledger, auth)

	// прикладные эндпоинты (под JWT)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("/api/transactions", h.transactionsRoute)
	apiMux.HandleFunc("/api/transactions/bulk", h.transactionsBulkRoute)
	apiMux.HandleFunc("/api/transactions/export.csv", h.exportCSVRoute)
	apiMux.HandleFunc("/api/transactions/import.csv", h.importCSVRoute)
	apiMux.HandleFunc("/api/budgets", h.budgetsRoute)
	apiMux.HandleFunc("/api/reports/summary", h.reportsSummaryRoute)
	protectedAPI := JWTMiddleware(jwtSecret)(apiMux)

	// корневой роутер: публичное + защищенное поддерево /api/
	root := http.NewServeMux()
	root.HandleFunc("/ping", pingHandler)
	root.HandleFunc("/auth/register", h.authRoute(h.register))
	root.HandleFunc("/auth/login", h.authRoute(h.login))
	root.Handle("/api/", protectedAPI)

	// документация API (публично): Swagger UI и спецификация OpenAPI
	root.HandleFunc("/docs", swaggerUIHandler)
	root.HandleFunc("/openapi.yaml", openAPIHandler)

	// ко всем применяется таймаут запроса, снаружи — логирование
	timeout := TimeoutMiddleware(RequestTimeout())
	return LoggingMiddleware(timeout(root))
}

func pingHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "pong"})
}

// разрешает только POST для /auth/*
func (h *Handlers) authRoute(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
			return
		}
		next(w, r)
	}
}

func (h *Handlers) transactionsRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listTransactions(w, r)
	case http.MethodPost:
		h.createTransaction(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}

func (h *Handlers) transactionsBulkRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.bulkTransactions(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}

func (h *Handlers) exportCSVRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.exportCSV(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}

func (h *Handlers) importCSVRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.importCSV(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}

func (h *Handlers) budgetsRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.listBudgets(w, r)
	case http.MethodPost:
		h.createBudget(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}

func (h *Handlers) reportsSummaryRoute(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.reportSummary(w, r)
	default:
		writeError(w, http.StatusMethodNotAllowed, "недопустимый метод")
	}
}
