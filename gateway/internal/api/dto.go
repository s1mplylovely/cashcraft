package api

import ledgerv1 "gateway/proto/ledger/v1"

// запросы

type CreateTransactionRequest struct {
	Amount      float64
	Category    string
	Description string
	Date        string
}

func (r CreateTransactionRequest) ToProto() *ledgerv1.CreateTransactionRequest {
	return &ledgerv1.CreateTransactionRequest{
		Amount: r.Amount,
		Category: r.Category,
		Description: r.Description,
		Date: r.Date,
	}
}

type CreateBudgetRequest struct {
	Category string
	Limit float64
	Period string
}

func (r CreateBudgetRequest) ToProto() *ledgerv1.CreateBudgetRequest {
	return &ledgerv1.CreateBudgetRequest{
		Category: r.Category,
		Limit: r.Limit,
		Period: r.Period,
	}
}

// ответы

type TransactionResponse struct {
	ID int
	Amount float64
	Category string
	Description string
	Date string
}

func NewTransactionResponse(tx *ledgerv1.Transaction) TransactionResponse {
	return TransactionResponse{
		ID: int(tx.GetId()),
		Amount: tx.GetAmount(),
		Category: tx.GetCategory(),
		Description: tx.GetDescription(),
		Date: tx.GetDate(),
	}
}

type BudgetResponse struct {
	Category string
	Limit float64
	Period string
}

func NewBudgetResponse(b *ledgerv1.Budget) BudgetResponse {
	return BudgetResponse{
		Category: b.GetCategory(),
		Limit: b.GetLimit(),
		Period: b.GetPeriod(),
	}
}

// сводка пакетного импорта

type BulkImportErrorResponse struct {
	Index int `json:"index"`
	Error string `json:"error"`
}

type BulkSummaryResponse struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
	Errors []BulkImportErrorResponse `json:"errors"`
}

func NewBulkSummaryResponse(resp *ledgerv1.BulkImportResponse) BulkSummaryResponse {
	out := BulkSummaryResponse{
		Accepted: int(resp.GetAccepted()),
		Rejected: int(resp.GetRejected()),
		Errors: make([]BulkImportErrorResponse, 0, len(resp.GetErrors())),
	}
	for _, e := range resp.GetErrors() {
		out.Errors = append(out.Errors, BulkImportErrorResponse{Index: int(e.GetIndex()), Error: e.GetError()})
	}
	return out
}
