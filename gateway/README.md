# gateway

HTTP API CashCraft на `:8080`. **gRPC-клиент** Ledger.

## Инициализация сервиса

На старте `main` создает gRPC-клиент по адресу из `LEDGER_ADDR` (в compose - `ledger:50051`, локально - `localhost:50051`) и передает его в конструктор обработчиков:

```go
conn, _ := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
defer conn.Close()
client := ledgerv1.NewLedgerServiceClient(conn)
http.ListenAndServe(":8080", api.NewRouter(client))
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

## Маппинг gRPC-кодов в HTTP

Обработчики переводят gRPC-статус в HTTP:

| gRPC код                         | HTTP | Тело |
|----------------------------------|------|------|
| `InvalidArgument`                | 400  | `{"error":"<сообщение>"}` |
| `FailedPrecondition` / `Aborted` | 409  | `{"error":"бюджет превышен"}` |
| `DeadlineExceeded` / `Canceled`  | 504  | `{"error":"превышен таймаут обработки запроса"}` |
| прочие                           | 500  | `{"error":"internal server error"}` |

Публикация стенда на VM — см. [`README_DEPLOY.md`](README_DEPLOY.md).

### Отчет

Ответ - объект формата «категория → сумма»: `{"еда":1234.56,"транспорт":789.00}`.
По умолчанию интервал - текущий месяц. Суммы считаются конкурентно внутри сервиса Ledger, результат кэшируется в Redis на 30 секунд.

## Таймаут запроса (middleware)

`TimeoutMiddleware` на каждый запрос ставит `context.WithTimeout` (по умолчанию `2s`, меняется через `GATEWAY_TIMEOUT` формат `time.Duration`) и пробрасывает ctx в обработчики через `r.Context()`. Обработчик выполняется под буфером: если не уложился - клиент получает `504 Gateway Timeout`, а отмененный ctx прерывает SQL-операции.
