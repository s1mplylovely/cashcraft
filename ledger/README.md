# ledger

Сервис учета — отдельный процесс с **gRPC-сервером** (`:50051`). Данные в PostgreSQL, кеш отчетов и списка бюджетов — в Redis. Если Redis недоступен, домен работает напрямую с БД.

## gRPC

- Контракт: `proto/ledger/v1/ledger.proto` (в корне репозитория), сгенерированный код — в `ledger/proto/ledger/v1/`.
- `internal/grpcserver` — адаптер: реализует `LedgerServiceServer`, проксирует вызовы в `service.Service`, отображает домен ↔ protobuf и доменные ошибки в gRPC-статусы.
- `cmd/server` — процесс: собирает сервис через фабрику (`app.New`), поднимает gRPC на `0.0.0.0:$GRPC_PORT` (по умолчанию `50051`).

## Структура

```
ledger/
├── ledger.go                 Публичный пакет: интерфейс Service, фабрика New,
│                             псевдонимы типов и ошибок. Единственный пакет,
│                             который импортирует Gateway.
├── cmd/ledger/main.go        CLI: собирает сервис через фабрику, грузит budgets.json
├── internal/
│   ├── domain/               Домен: сущности (Transaction, Budget), их Validate(),
│   │   ├── entity.go         и КОНТРАКТЫ репозиториев (интерфейсы)
│   │   └── repository.go     Budget/Expense/VersionRepository, TxManager
│   ├── repository/pg/        Реализация контрактов поверх PostgreSQL (pgx)
│   │   ├── tx.go             транзакции (READ COMMITTED / снимок REPEATABLE READ RO)
│   │   ├── budget.go         upsert / get-for-update / list
│   │   ├── expense.go        insert / list / sum-by-category / sums-by-period (GROUP BY)
│   │   └── version.go        версия данных пользователя (ключ кеша)
│   ├── service/              Прикладной слой: интерфейс Service + реализация
│   │   ├── service.go        Service, ReportSummary, порт Cache
│   │   └── ledger_service.go валидация + бизнес-правило бюджета + отчет/кеш
│   ├── app/                  Сборка: env→sql.Open→репозитории→сервис
│   │   └── app.go            
│   ├── cache/                Адаптер Redis (реализует порт service.Cache)
│   │   └── redis.go          + тесты на реальном Redis (Testcontainers)
│   ├── metrics/              счётчики кеша, /metrics в формате Prometheus
│   └── testfakes/            in-memory репозитории для тестов без БД
├── migrations/               SQL-миграции
└── budgets.json              данные для первичного наполнения
```

## Запуск CLI

```bash
cd cashcraft
go run ./ledger/cmd/ledger
```
