package domain

import "context"

// контракт хранилища бюджетов (с изоляцией данных по пользователям)
type BudgetRepository interface {
	// добавляет или обновляет бюджет категории пользователя
	Upsert(ctx context.Context, userID string, b Budget) error
	// возвращает бюджет категории пользователя и блокирует его строку до конца транзакции;
	// found=false, если бюджета нет. Вызывать внутри TxManager.WithinTx
	GetForUpdate(ctx context.Context, userID, category string) (b Budget, found bool, err error)
	// возвращает все бюджеты пользователя
	List(ctx context.Context, userID string) ([]Budget, error)
}

// сумма расходов по одной категории
type CategorySum struct {
	Category string
	Sum      float64
}

// контракт хранилища расходов (с изоляцией данных по пользователям)
type ExpenseRepository interface {
	// добавляет расход пользователя и записывает сгенерированный id в tx.ID
	Add(ctx context.Context, userID string, tx *Transaction) error
	// возвращает все расходы пользователя
	List(ctx context.Context, userID string) ([]Transaction, error)
	// возвращает сумму расходов пользователя по категории за [from, to]
	// (YYYY-MM-DD, включительно)
	SumByCategoryBetween(ctx context.Context, userID, category, from, to string) (float64, error)
	// возвращает суммы расходов пользователя по категориям за [from, to]
	// одним запросом (GROUP BY), отсортированные по категории
	SumsByCategoryBetween(ctx context.Context, userID, from, to string) ([]CategorySum, error)
}

// версия данных пользователя: монотонный счетчик, который растет при каждой
// записи и входит в ключ кеша
type VersionRepository interface {
	// текущая версия (0, если пользователь еще ничего не записывал)
	Get(ctx context.Context, userID string) (int64, error)
	// увеличивает версию и возвращает новое значение.
	// Вызывать в той же транзакции, что и запись данных.
	Bump(ctx context.Context, userID string) (int64, error)
}

// управление транзакциями; транзакция передается репозиториям через ctx
type TxManager interface {
	// выполняет fn в транзакции чтения-записи (READ COMMITTED), ошибка fn — откат, иначе коммит
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
	// выполняет fn в транзакции REPEATABLE READ READ ONLY:
	// все чтения внутри fn видят один и тот же снимок данных
	WithinSnapshot(ctx context.Context, fn func(ctx context.Context) error) error
}
