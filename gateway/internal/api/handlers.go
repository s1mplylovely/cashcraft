package api

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	authv1 "gateway/proto/auth/v1"
	ledgerv1 "gateway/proto/ledger/v1"
)

type Handlers struct {
	ledger ledgerv1.LedgerServiceClient
	auth   authv1.AuthServiceClient
}

func NewHandlers(ledger ledgerv1.LedgerServiceClient, auth authv1.AuthServiceClient) *Handlers {
	return &Handlers{ledger: ledger, auth: auth}
}

func writeJSON(w http.ResponseWriter, statusCode int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(statusCode)
	if data != nil {
		_ = json.NewEncoder(w).Encode(data)
	}
}

func writeError(w http.ResponseWriter, statusCode int, msg string) {
	writeJSON(w, statusCode, map[string]string{"error": msg})
}

// переводит gRPC-статус в HTTP-код и JSON-ошибку
func writeGRPCError(w http.ResponseWriter, err error) {
	st, _ := status.FromError(err)
	switch st.Code() {
	case codes.InvalidArgument:
		writeError(w, http.StatusBadRequest, st.Message())
	case codes.FailedPrecondition, codes.Aborted:
		writeError(w, http.StatusConflict, "бюджет превышен")
	case codes.AlreadyExists:
		writeError(w, http.StatusConflict, st.Message())
	case codes.Unauthenticated:
		writeError(w, http.StatusUnauthorized, st.Message())
	case codes.DeadlineExceeded, codes.Canceled:
		writeError(w, http.StatusGatewayTimeout, "превышен таймаут обработки запроса")
	default:
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

// Auth: регистрация и логин (публичные эндпоинты)

func (h *Handlers) register(w http.ResponseWriter, r *http.Request) {
	var req AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	resp, err := h.auth.Register(r.Context(), &authv1.RegisterRequest{Email: req.Email, Password: req.Password})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	// id созданного пользователя приходит отдельным полем gRPC-ответа;
	// возвращаем его клиенту (Apps Script сохраняет и шлет в X-User-Id)
	writeJSON(w, http.StatusCreated, RegisterResponse{Token: resp.GetToken(), ID: int(resp.GetUserId())})
}

func (h *Handlers) login(w http.ResponseWriter, r *http.Request) {
	var req AuthRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	resp, err := h.auth.Login(r.Context(), &authv1.LoginRequest{Email: req.Email, Password: req.Password})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, TokenResponse{Token: resp.GetToken()})
}

// CSV экспорт/импорт

// выгружает все транзакции в CSV (id,amount,category,description,date)
func (h *Handlers) exportCSV(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ledger.ListTransactions(ledgerCtx(r), &emptypb.Empty{})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "amount", "category", "description", "date"})
	for _, tx := range resp.GetTransactions() {
		_ = cw.Write([]string{
			strconv.Itoa(int(tx.GetId())),
			strconv.FormatFloat(tx.GetAmount(), 'f', 2, 64),
			tx.GetCategory(), tx.GetDescription(), tx.GetDate(),
		})
	}
	cw.Flush()
}

// загружает транзакции из CSV (заголовок amount,category,description,date)
// и импортирует их через Ledger (worker-pool); возвращает сводку: принято,
// отклонено и ошибки по индексам строк данных
func (h *Handlers) importCSV(w http.ResponseWriter, r *http.Request) {
	reader := csv.NewReader(r.Body)
	reader.FieldsPerRecord = -1
	records, err := reader.ReadAll()
	if err != nil {
		writeError(w, http.StatusBadRequest, "некорректный CSV: "+err.Error())
		return
	}
	if len(records) > 0 && strings.EqualFold(strings.TrimSpace(records[0][0]), "amount") {
		records = records[1:] // пропускаем заголовок
	}

	var (
		pbReqs      []*ledgerv1.CreateTransactionRequest
		origIndex   []int
		parseErrors []BulkImportErrorResponse
	)
	for i, rec := range records {
		if len(rec) < 4 {
			parseErrors = append(parseErrors, BulkImportErrorResponse{Index: i, Error: "ожидается 4 поля: amount,category,description,date"})
			continue
		}
		amount, aerr := strconv.ParseFloat(strings.TrimSpace(rec[0]), 64)
		if aerr != nil {
			parseErrors = append(parseErrors, BulkImportErrorResponse{Index: i, Error: "некорректная сумма: " + rec[0]})
			continue
		}
		pbReqs = append(pbReqs, &ledgerv1.CreateTransactionRequest{
			Amount: amount, Category: strings.TrimSpace(rec[1]),
			Description: strings.TrimSpace(rec[2]), Date: strings.TrimSpace(rec[3]),
		})
		origIndex = append(origIndex, i)
	}

	resp, err := h.ledger.BulkImport(ledgerCtx(r), &ledgerv1.BulkImportRequest{Transactions: pbReqs})
	if err != nil {
		writeGRPCError(w, err)
		return
	}

	summary := BulkSummaryResponse{
		Accepted: int(resp.GetAccepted()),
		Rejected: int(resp.GetRejected()) + len(parseErrors),
		Errors:   make([]BulkImportErrorResponse, 0, len(parseErrors)+len(resp.GetErrors())),
	}
	summary.Errors = append(summary.Errors, parseErrors...)
	for _, e := range resp.GetErrors() {
		summary.Errors = append(summary.Errors, BulkImportErrorResponse{Index: origIndex[e.GetIndex()], Error: e.GetError()})
	}
	writeJSON(w, http.StatusOK, summary)
}

func (h *Handlers) createTransaction(w http.ResponseWriter, r *http.Request) {
	var req CreateTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	tx, err := h.ledger.AddTransaction(ledgerCtx(r), req.ToProto())
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, NewTransactionResponse(tx))
}

func (h *Handlers) bulkTransactions(w http.ResponseWriter, r *http.Request) {
	var reqs []CreateTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&reqs); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	pbReqs := make([]*ledgerv1.CreateTransactionRequest, len(reqs))
	for i, req := range reqs {
		pbReqs[i] = req.ToProto()
	}

	workers := 0
	if v := r.URL.Query().Get("workers"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			workers = n
		}
	}

	resp, err := h.ledger.BulkImport(ledgerCtx(r), &ledgerv1.BulkImportRequest{
		Transactions: pbReqs,
		Workers:      int32(workers),
	})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, NewBulkSummaryResponse(resp))
}

func (h *Handlers) listTransactions(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ledger.ListTransactions(ledgerCtx(r), &emptypb.Empty{})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	out := make([]TransactionResponse, 0, len(resp.GetTransactions()))
	for _, tx := range resp.GetTransactions() {
		out = append(out, NewTransactionResponse(tx))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *Handlers) createBudget(w http.ResponseWriter, r *http.Request) {
	var req CreateBudgetRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	b, err := h.ledger.SetBudget(ledgerCtx(r), req.ToProto())
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, NewBudgetResponse(b))
}

func (h *Handlers) listBudgets(w http.ResponseWriter, r *http.Request) {
	resp, err := h.ledger.ListBudgets(ledgerCtx(r), &emptypb.Empty{})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	out := make([]BudgetResponse, 0, len(resp.GetBudgets()))
	for _, b := range resp.GetBudgets() {
		out = append(out, NewBudgetResponse(b))
	}
	writeJSON(w, http.StatusOK, out)
}

// отдает агрегированный отчёт за интервал [from, to];
// параметры from/to — в query, формат YYYY-MM-DD; по умолчанию — текущий месяц
func (h *Handlers) reportSummary(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	from := r.URL.Query().Get("from")
	if from == "" {
		from = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	to := r.URL.Query().Get("to")
	if to == "" {
		to = now.Format("2006-01-02")
	}

	resp, err := h.ledger.GetReportSummary(ledgerCtx(r), &ledgerv1.ReportSummaryRequest{From: from, To: to})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, NewReportResponse(resp))
}
