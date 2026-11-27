# gateway

HTTP API CashCraft на `:8080`. Зависит только от интерфейса сервиса `ledger.Service` и фабрики `ledger.New` (пакет `ledger`).

## Инициализация сервиса

На старте `main` получает готовый сервис через фабрику и передает его в конструктор HTTP-обработчиков:

```go
svc, closeFn, err := ledger.New(ctx)   // фабрика сама открывает БД/Redis
if err != nil {
    log.Fatalf("Gateway: не удалось инициализировать Ledger: %v", err)
}
defer closeFn()                        // освобождение ресурсов при выходе

http.ListenAndServe(":8080", api.NewRouter(svc))
```

`api.NewRouter(svc)` создаёт `Handlers{svc}`; каждый обработчик вызывает методы сервиса (`svc.SetBudget`, `svc.AddTransaction`, …). Детали хранения скрыты за интерфейсом.

## Запуск

```bash
cd app
go run ./gateway
```

## Эндпоинты

| Метод | Путь                     | Коды ответов |
|-------|--------------------------|--------------|
| GET   | `/ping`                  | 200 |
| POST  | `/api/budgets`           | 201 / 400 |
| GET   | `/api/budgets`           | 200 |
| POST  | `/api/transactions`      | 201 / 400 / 409 |
| POST  | `/api/transactions/bulk` | 200 / 400 / 504 |
| GET   | `/api/transactions`      | 200 |
| GET   | `/api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD`   | 200 / 400 |

### Маппинг ошибок

- невалидный JSON -> `400` `{"error":"некорректный JSON: ..."}`
- провал валидации (пустая категория, нулевая/отрицательная сумма, дата) -> `400`
- превышение бюджета -> `409` `{"error":"бюджет превышен"}`
- некорректные `from`/`to` в отчете -> `400`
- таймаут/отмена запроса → `504` `{"error":"превышен таймаут обработки запроса"}`

Все ответы — `Content-Type: application/json; charset=utf-8`

### Отчет

Ответ - объект формата «категория → сумма»: `{"еда":1234.56,"транспорт":789.00}`.
По умолчанию интервал - текущий месяц. Суммы считаются конкурентно внутри сервиса Ledger, результат кэшируется в Redis на 30 секунд.

## Таймаут запроса (middleware)

`TimeoutMiddleware` на каждый запрос ставит `context.WithTimeout` (по умолчанию `2s`, меняется через `GATEWAY_TIMEOUT` формат `time.Duration`) и пробрасывает ctx в обработчики через `r.Context()`. Обработчик выполняется под буфером: если не уложился - клиент получает `504 Gateway Timeout`, а отмененный ctx прерывает SQL-операции.
