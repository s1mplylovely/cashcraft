package domain

import (
	"errors"
	"fmt"
	"time"
)

type Transaction struct {
	ID          int
	Amount      float64
	Category    string
	Description string
	Date        string // формат YYYY-MM-DD
}

type Budget struct {
	Category string
	Limit    float64
	Period   string // PeriodMonth / PeriodYear
}

// периоды бюджета
const (
	PeriodMonth = "месяц"
	PeriodYear  = "год"
)

var (
	ErrZeroAmount       = errors.New("сумма транзакции не может быть 0")
	ErrNegativeAmount   = errors.New("сумма транзакции не может быть отрицательной")
	ErrEmptyCategory    = errors.New("категория не может быть пустой")
	ErrInvalidDate      = errors.New("некорректный формат даты, ожидается YYYY-MM-DD")
	ErrNotPositiveLimit = errors.New("лимит бюджета должен быть положительным числом")
	ErrInvalidPeriod    = errors.New(`период бюджета должен быть "месяц" или "год"`)
	ErrBudgetExceeded   = errors.New("budget exceeded")
)

// проверяет корректность расхода
func (tx Transaction) Validate() error {
	if tx.Amount == 0 {
		return ErrZeroAmount
	}
	if tx.Amount < 0 {
		return fmt.Errorf("%w: %.2f", ErrNegativeAmount, tx.Amount)
	}
	if tx.Category == "" {
		return ErrEmptyCategory
	}
	if _, err := time.Parse("2006-01-02", tx.Date); err != nil {
		return fmt.Errorf("%w: %q", ErrInvalidDate, tx.Date)
	}
	return nil
}

// проверяет корректность бюджета
func (b Budget) Validate() error {
	if b.Category == "" {
		return ErrEmptyCategory
	}
	if b.Limit <= 0 {
		return fmt.Errorf("%w: %.2f", ErrNotPositiveLimit, b.Limit)
	}
	if b.Period != PeriodMonth && b.Period != PeriodYear {
		return fmt.Errorf("%w: %q", ErrInvalidPeriod, b.Period)
	}
	return nil
}

// возвращает границы календарного периода бюджета [from, to] (YYYY-MM-DD,
// включительно), в который попадает дата date (YYYY-MM-DD)
func (b Budget) PeriodBounds(date string) (from, to string, err error) {
	d, err := time.Parse("2006-01-02", date)
	if err != nil {
		return "", "", fmt.Errorf("%w: %q", ErrInvalidDate, date)
	}
	var start, end time.Time
	switch b.Period {
	case PeriodMonth:
		start = time.Date(d.Year(), d.Month(), 1, 0, 0, 0, 0, time.UTC)
		end = start.AddDate(0, 1, -1)
	case PeriodYear:
		start = time.Date(d.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		end = time.Date(d.Year(), time.December, 31, 0, 0, 0, 0, time.UTC)
	default:
		return "", "", fmt.Errorf("%w: %q", ErrInvalidPeriod, b.Period)
	}
	return start.Format("2006-01-02"), end.Format("2006-01-02"), nil
}

// используется HTTP-слоем для выбора кода ответа 400
func IsValidation(err error) bool {
	switch {
	case errors.Is(err, ErrZeroAmount),
		errors.Is(err, ErrNegativeAmount),
		errors.Is(err, ErrEmptyCategory),
		errors.Is(err, ErrInvalidDate),
		errors.Is(err, ErrNotPositiveLimit),
		errors.Is(err, ErrInvalidPeriod):
		return true
	default:
		return false
	}
}
