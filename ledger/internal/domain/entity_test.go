package domain

import (
	"testing"

	"ledger/internal/assert"
)

// table-driven проверка правил валидации расхода.
// Validate - чистая функция, поэтому тест и подтесты параллельные.
func TestTransaction_Validate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		tx      Transaction
		wantErr error // nil -> успех; иначе ожидается errors.Is(err, wantErr)
	}{
		{name: "валидная транзакция", tx: Transaction{Amount: 1500.50, Category: "еда", Date: "2026-09-19"}},
		{name: "нулевая сумма", tx: Transaction{Amount: 0, Category: "еда", Date: "2026-09-19"}, wantErr: ErrZeroAmount},
		{name: "отрицательная сумма", tx: Transaction{Amount: -100, Category: "еда", Date: "2026-09-19"}, wantErr: ErrNegativeAmount},
		{name: "пустая категория", tx: Transaction{Amount: 100, Category: "", Date: "2026-09-19"}, wantErr: ErrEmptyCategory},
		{name: "некорректная дата", tx: Transaction{Amount: 100, Category: "еда", Date: "27.09.2026"}, wantErr: ErrInvalidDate},
		{name: "пустая дата", tx: Transaction{Amount: 100, Category: "еда", Date: ""}, wantErr: ErrInvalidDate},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.tx.Validate()
			if tc.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.Error(t, err)
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}

// table-driven проверка правил валидации бюджета
func TestBudget_Validate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		b       Budget
		wantErr error
	}{
		{name: "валидный бюджет", b: Budget{Category: "еда", Limit: 5000, Period: "месяц"}},
		{name: "годовой бюджет", b: Budget{Category: "еда", Limit: 1, Period: "год"}},
		{name: "без периода", b: Budget{Category: "еда", Limit: 1}, wantErr: ErrInvalidPeriod},
		{name: "неизвестный период", b: Budget{Category: "еда", Limit: 1, Period: "неделя"}, wantErr: ErrInvalidPeriod},
		{name: "пустая категория", b: Budget{Category: "", Limit: 5000, Period: "месяц"}, wantErr: ErrEmptyCategory},
		{name: "нулевой лимит", b: Budget{Category: "еда", Limit: 0, Period: "месяц"}, wantErr: ErrNotPositiveLimit},
		{name: "отрицательный лимит", b: Budget{Category: "еда", Limit: -100, Period: "месяц"}, wantErr: ErrNotPositiveLimit},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.b.Validate()
			if tc.wantErr == nil {
				assert.NoError(t, err)
				return
			}
			assert.Error(t, err)
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}
}

// границы календарного периода бюджета для даты транзакции
func TestBudget_PeriodBounds(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, period, date string
		from, to           string
		wantErr            error
	}{
		{name: "месяц: середина", period: PeriodMonth, date: "2026-09-15", from: "2026-09-01", to: "2026-09-30"},
		{name: "месяц: первый день", period: PeriodMonth, date: "2026-09-01", from: "2026-09-01", to: "2026-09-30"},
		{name: "месяц: 31 декабря", period: PeriodMonth, date: "2026-12-31", from: "2026-12-01", to: "2026-12-31"},
		{name: "месяц: февраль високосного", period: PeriodMonth, date: "2028-02-10", from: "2028-02-01", to: "2028-02-29"},
		{name: "месяц: февраль обычного", period: PeriodMonth, date: "2026-02-28", from: "2026-02-01", to: "2026-02-28"},
		{name: "год", period: PeriodYear, date: "2026-07-04", from: "2026-01-01", to: "2026-12-31"},
		{name: "неизвестный период", period: "неделя", date: "2026-07-04", wantErr: ErrInvalidPeriod},
		{name: "плохая дата", period: PeriodMonth, date: "2026-13-01", wantErr: ErrInvalidDate},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			from, to, err := Budget{Period: tc.period}.PeriodBounds(tc.date)
			if tc.wantErr != nil {
				assert.ErrorIs(t, err, tc.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.Equal(t, tc.from, from)
			assert.Equal(t, tc.to, to)
		})
	}
}

func TestIsValidation_Period(t *testing.T) {
	t.Parallel()
	assert.True(t, IsValidation(Budget{Category: "еда", Limit: 1}.Validate()))
}
