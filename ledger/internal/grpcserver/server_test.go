package grpcserver

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"ledger/internal/assert"
	"ledger/internal/domain"
	"ledger/internal/service"
	ledgerv1 "ledger/proto/ledger/v1"
)

// подменная реализация service.Service для проверки маппинга ошибок
type fakeSvc struct {
	addErr    error
	reportErr error
}

func (f *fakeSvc) SetBudget(context.Context, domain.Budget) error { return nil }
func (f *fakeSvc) ListBudgets(context.Context) ([]domain.Budget, error) {
	return []domain.Budget{{Category: "еда", Limit: 5000, Period: "месяц"}}, nil
}
func (f *fakeSvc) AddTransaction(_ context.Context, tx *domain.Transaction) error {
	if f.addErr != nil {
		return f.addErr
	}
	tx.ID = 1
	return nil
}
func (f *fakeSvc) ListTransactions(context.Context) ([]domain.Transaction, error) {
	return []domain.Transaction{{ID: 1, Amount: 100, Category: "еда", Date: "2026-09-19"}}, nil
}
func (f *fakeSvc) GetReportSummary(context.Context, string, string) (service.Report, error) {
	if f.reportErr != nil {
		return service.Report{}, f.reportErr
	}
	return service.Report{
		Total:      100,
		Categories: []service.CategoryReport{{Category: "еда", Spent: 100, Limit: 5000, Percent: 2}},
	}, nil
}
func (f *fakeSvc) BulkImport(context.Context, []domain.Transaction, int) (service.ImportSummary, error) {
	return service.ImportSummary{Accepted: 1, Rejected: 1, Errors: []service.ImportError{{Index: 1, Error: "boom"}}}, nil
}

var _ service.Service = (*fakeSvc)(nil)

func TestServer_AddTransaction_OK(t *testing.T) {
	srv := New(&fakeSvc{})
	tx, err := srv.AddTransaction(context.Background(),
		&ledgerv1.CreateTransactionRequest{Amount: 100, Category: "еда", Date: "2026-09-19"})
	assert.NoError(t, err)
	assert.Equal(t, int64(1), tx.GetId())
}

func TestServer_ErrorMapping(t *testing.T) {
	cases := []struct {
		name string
		err  error
		code codes.Code
	}{
		{"budget exceeded", domain.ErrBudgetExceeded, codes.FailedPrecondition},
		{"validation", domain.ErrEmptyCategory, codes.InvalidArgument},
		{"deadline", context.DeadlineExceeded, codes.DeadlineExceeded},
		{"canceled", context.Canceled, codes.Canceled},
		{"internal", errors.New("db down"), codes.Internal},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := New(&fakeSvc{addErr: tc.err})
			_, err := srv.AddTransaction(context.Background(),
				&ledgerv1.CreateTransactionRequest{Amount: 100, Category: "еда", Date: "2026-09-19"})
			assert.Equal(t, tc.code, status.Code(err))
		})
	}
}

func TestServer_ReportAndList(t *testing.T) {
	srv := New(&fakeSvc{})
	ctx := context.Background()

	rep, err := srv.GetReportSummary(ctx, &ledgerv1.ReportSummaryRequest{From: "2026-09-01", To: "2026-09-30"})
	assert.NoError(t, err)
	assert.Equal(t, 100.0, rep.GetTotal())
	assert.Len(t, rep.GetCategories(), 1)

	list, err := srv.ListTransactions(ctx, &emptypb.Empty{})
	assert.NoError(t, err)
	assert.Len(t, list.GetTransactions(), 1)

	budgets, err := srv.ListBudgets(ctx, &emptypb.Empty{})
	assert.NoError(t, err)
	assert.Len(t, budgets.GetBudgets(), 1)
}

func TestServer_BulkImport(t *testing.T) {
	srv := New(&fakeSvc{})
	resp, err := srv.BulkImport(context.Background(), &ledgerv1.BulkImportRequest{
		Transactions: []*ledgerv1.CreateTransactionRequest{{Amount: 100, Category: "еда", Date: "2026-09-19"}},
	})
	assert.NoError(t, err)
	assert.Equal(t, int32(1), resp.GetAccepted())
	assert.Equal(t, int32(1), resp.GetRejected())
	assert.Len(t, resp.GetErrors(), 1)
}
