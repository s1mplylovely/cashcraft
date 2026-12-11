// gRPC-адаптер над прикладным сервисом Ledger
package grpcserver

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	ledgerv1 "ledger/proto/ledger/v1"

	"ledger/internal/domain"
	"ledger/internal/service"
)

// реализует ledgerv1.LedgerServiceServer
type Server struct {
	ledgerv1.UnimplementedLedgerServiceServer
	svc service.Service
}

func New(svc service.Service) *Server {
	return &Server{svc: svc}
}

// отображает доменные/контекстные ошибки в gRPC-статусы
func toStatus(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, err.Error())
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, err.Error())
	case errors.Is(err, domain.ErrBudgetExceeded):
		return status.Error(codes.FailedPrecondition, err.Error())
	case domain.IsValidation(err):
		return status.Error(codes.InvalidArgument, err.Error())
	default:
		return status.Error(codes.Internal, err.Error())
	}
}

func txToProto(tx domain.Transaction) *ledgerv1.Transaction {
	return &ledgerv1.Transaction{
		Id:          int64(tx.ID),
		Amount:      tx.Amount,
		Category:    tx.Category,
		Description: tx.Description,
		Date:        tx.Date,
	}
}

func budgetToProto(b domain.Budget) *ledgerv1.Budget {
	return &ledgerv1.Budget{
		Category: b.Category,
		Limit:    b.Limit,
		Period:   b.Period,
	}
}

func (s *Server) AddTransaction(ctx context.Context, req *ledgerv1.CreateTransactionRequest) (*ledgerv1.Transaction, error) {
	tx := domain.Transaction{
		Amount:      req.GetAmount(),
		Category:    req.GetCategory(),
		Description: req.GetDescription(),
		Date:        req.GetDate(),
	}
	if err := s.svc.AddTransaction(ctx, &tx); err != nil {
		return nil, toStatus(err)
	}
	return txToProto(tx), nil
}

func (s *Server) ListTransactions(ctx context.Context, _ *emptypb.Empty) (*ledgerv1.ListTransactionsResponse, error) {
	list, err := s.svc.ListTransactions(ctx)
	if err != nil {
		return nil, toStatus(err)
	}
	out := &ledgerv1.ListTransactionsResponse{Transactions: make([]*ledgerv1.Transaction, 0, len(list))}
	for _, tx := range list {
		out.Transactions = append(out.Transactions, txToProto(tx))
	}
	return out, nil
}

func (s *Server) SetBudget(ctx context.Context, req *ledgerv1.CreateBudgetRequest) (*ledgerv1.Budget, error) {
	b := domain.Budget{
		Category: req.GetCategory(),
		Limit:    req.GetLimit(),
		Period:   req.GetPeriod(),
	}
	if err := s.svc.SetBudget(ctx, b); err != nil {
		return nil, toStatus(err)
	}
	return budgetToProto(b), nil
}

func (s *Server) ListBudgets(ctx context.Context, _ *emptypb.Empty) (*ledgerv1.ListBudgetsResponse, error) {
	list, err := s.svc.ListBudgets(ctx)
	if err != nil {
		return nil, toStatus(err)
	}
	out := &ledgerv1.ListBudgetsResponse{Budgets: make([]*ledgerv1.Budget, 0, len(list))}
	for _, b := range list {
		out.Budgets = append(out.Budgets, budgetToProto(b))
	}
	return out, nil
}

func (s *Server) GetReportSummary(ctx context.Context, req *ledgerv1.ReportSummaryRequest) (*ledgerv1.ReportSummaryResponse, error) {
	report, err := s.svc.GetReportSummary(ctx, req.GetFrom(), req.GetTo())
	if err != nil {
		return nil, toStatus(err)
	}
	resp := &ledgerv1.ReportSummaryResponse{
		Total:      report.Total,
		Categories: make([]*ledgerv1.CategoryReport, 0, len(report.Categories)),
	}
	for _, c := range report.Categories {
		resp.Categories = append(resp.Categories, &ledgerv1.CategoryReport{
			Category: c.Category, Spent: c.Spent, Limit: c.Limit, Percent: c.Percent,
		})
	}
	return resp, nil
}

func (s *Server) BulkImport(ctx context.Context, req *ledgerv1.BulkImportRequest) (*ledgerv1.BulkImportResponse, error) {
	txs := make([]domain.Transaction, len(req.GetTransactions()))
	for i, r := range req.GetTransactions() {
		txs[i] = domain.Transaction{
			Amount:      r.GetAmount(),
			Category:    r.GetCategory(),
			Description: r.GetDescription(),
			Date:        r.GetDate(),
		}
	}

	summary, err := s.svc.BulkImport(ctx, txs, int(req.GetWorkers()))
	if err != nil {
		// BulkImport при отмене возвращает частичную сводку и ctx.Err()
		return nil, toStatus(err)
	}

	resp := &ledgerv1.BulkImportResponse{
		Accepted: int32(summary.Accepted),
		Rejected: int32(summary.Rejected),
		Errors:   make([]*ledgerv1.ImportError, 0, len(summary.Errors)),
	}
	for _, e := range summary.Errors {
		resp.Errors = append(resp.Errors, &ledgerv1.ImportError{Index: int32(e.Index), Error: e.Error})
	}
	return resp, nil
}
