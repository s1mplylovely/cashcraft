package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	ledgerv1 "gateway/proto/ledger/v1"
)

type Handlers struct {
	client ledgerv1.LedgerServiceClient
}

func NewHandlers(client ledgerv1.LedgerServiceClient) *Handlers {
	return &Handlers{client: client}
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
	case codes.DeadlineExceeded, codes.Canceled:
		writeError(w, http.StatusGatewayTimeout, "превышен таймаут обработки запроса")
	default:
		writeError(w, http.StatusInternalServerError, "internal server error")
	}
}

func (h *Handlers) createTransaction(w http.ResponseWriter, r *http.Request) {
	var req CreateTransactionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "некорректный JSON: "+err.Error())
		return
	}
	tx, err := h.client.AddTransaction(r.Context(), req.ToProto())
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

	resp, err := h.client.BulkImport(r.Context(), &ledgerv1.BulkImportRequest{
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
	resp, err := h.client.ListTransactions(r.Context(), &emptypb.Empty{})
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
	b, err := h.client.SetBudget(r.Context(), req.ToProto())
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, NewBudgetResponse(b))
}

func (h *Handlers) listBudgets(w http.ResponseWriter, r *http.Request) {
	resp, err := h.client.ListBudgets(r.Context(), &emptypb.Empty{})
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

	resp, err := h.client.GetReportSummary(r.Context(), &ledgerv1.ReportSummaryRequest{From: from, To: to})
	if err != nil {
		writeGRPCError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp.GetTotals())
}
