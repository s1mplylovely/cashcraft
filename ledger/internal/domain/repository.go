package domain

import "context"

// контракт хранилища бюджетов (с изоляцией данных по пользователям)
type BudgetRepository interface {
	// добавляет или обновляет бюджет категории пользователя
	Upsert(ctx context.Context, userID string, b Budget) error
	// возвращает бюджет категории пользователя; found=false, если его нет
	GetByCategory(ctx context.Context, userID, category string) (b Budget, found bool, err error)
	// возвращает все бюджеты пользователя
	List(ctx context.Context, userID string) ([]Budget, error)
}

// контракт хранилища расходов (с изоляцией данных по пользователям)
type ExpenseRepository interface {
	// добавляет расход пользователя и записывает сгенерированный id в tx.ID
	Add(ctx context.Context, userID string, tx *Transaction) error
	// возвращает все расходы пользователя
	List(ctx context.Context, userID string) ([]Transaction, error)
	// возвращает сумму расходов пользователя по категории
	SumByCategory(ctx context.Context, userID, category string) (float64, error)
	// возвращает DISTINCT категории пользователя с расходами в [from, to]
	CategoriesBetween(ctx context.Context, userID, from, to string) ([]string, error)
	// возвращает сумму расходов пользователя по категории за [from, to]
	SumByCategoryBetween(ctx context.Context, userID, category, from, to string) (float64, error)
}
