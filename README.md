# CashCraft

Сервисы **Ledger** и **Gateway**:

- **ledger** (gRPC-сервер бизнес-логики) — доменная логика и работа с хранилищем; данные хранятся в PostgreSQL, отчеты и список бюджетов кэшируются в Redis с коротким TTL
- **gateway** (gRPC-клиент Ledger) — HTTP API (`:8080`)

```
HTTP  ─▶  gateway (gRPC-клиент)  ─gRPC(:50051)─▶  ledger (gRPC-сервер)  ─▶  PostgreSQL / Redis
```

Подробнее — [`ledger/README.md`](ledger/README.md), [`gateway/README.md`](gateway/README.md).

## Требования

- Docker + Docker Compose
- [goose](https://github.com/pressly/goose) для миграций:
  `go install github.com/pressly/goose/v3/cmd/goose@latest`
- Go 1.22+ — только для локальной сборки/тестов и генерации proto (директива `go 1.22.7`, образ сборки `golang:1.22-alpine`)

## Переменные окружения

Все настройки берутся из `.env` (скопируйте из `.env.example`). `docker-compose.yml` читает их через интерполяцию `${VAR}`.

| Переменная     | По умолчанию | Назначение                       |
|----------------|--------------|----------------------------------|
| `GOOSE_DBSTRING`  | `postgres://…@localhost:5432/cashapp?sslmode=disable`| DSN миграций goose **с хоста** |
| `GRPC_PORT`       | `50051`                                              | порт gRPC-сервера Ledger       |
| `LEDGER_ADDR`     | `ledger:50051` (локально `localhost:50051`)          | адрес Ledger для Gateway       |
| `GATEWAY_PORT`    | `8080`                                               | проброс HTTP-порта Gateway     |
| `GATEWAY_TIMEOUT` | `2s`                                                 | таймаут обработки HTTP-запроса |

PostgreSQL - приоритетно `DATABASE_URL`, иначе сборка DSN из частей:

| Переменная     | По умолчанию | Назначение                       |
|----------------|--------------|----------------------------------|
| `DATABASE_URL` | —            | полный DSN (имеет приоритет)     |
| `DB_HOST`      | `localhost`  | хост PostgreSQL                  |
| `DB_PORT`      | `5432`       | порт                             |
| `DB_USER`      | `postgres`   | пользователь                     |
| `DB_PASS`      | `postgres`   | пароль                           |
| `DB_NAME`      | `cashapp`    | имя базы                         |

Redis:

| Переменная       | По умолчанию     | Назначение            |
|------------------|------------------|-----------------------|
| `REDIS_ADDR`     | `localhost:6379` | адрес Redis           |
| `REDIS_DB`       | `0`              | номер БД Redis        |
| `REDIS_PASSWORD` | —                | пароль (опционально)  |

## Генерация gRPC-кода (proto)

Контракт: [`proto/ledger/v1/ledger.proto`](proto/ledger/v1/ledger.proto).
Код генерируется в оба модуля (`ledger/proto/...` и `gateway/proto/...`).

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
make proto # protoc в оба модуля (нужен установленный protoc)
```

## Контейнеризация

- `ledger/Dockerfile` — multi-stage образ gRPC-сервера (`cmd/server`), контекст сборки `./ledger`, порт `50051` (наружу в compose не публикуется).
- `gateway/Dockerfile` — multi-stage образ HTTP API, контекст `./gateway`, порт `8080`.
- Оба образа статические (`CGO_ENABLED=0 -ldflags "-s -w"`) на `alpine:latest`.
- `docker-compose.yml` — сервисы `db`, `redis`, `ledger`, `gateway`; внутри сети compose хосты — имена сервисов (`db`, `redis`, `ledger`).

## Зависимости Go (для локального запуска без Docker)

Внешние модули — `github.com/jackc/pgx/v5` (драйвер PostgreSQL) и `github.com/redis/go-redis/v9` (клиент Redis).

```bash
cd cashcraft
go work sync # синхронизировать workspace
```

## Запуск через Docker Compose (make + .env)

```bash
cd cashcraft
cp .env.example .env        # заполнить значения при необходимости

docker compose up -d db     # поднять БД (дождаться healthy: docker compose ps)
make migrate-up             # применить миграции к БД (goose, DSN из .env)
make compose-up             # поднять db + redis + ledger + gateway

# проверки:
curl http://localhost:8080/ping           # {"status":"pong"}
curl http://localhost:8080/api/transactions
```

Цели Makefile: `make build` (бинари gateway+ledger), `make test`, `make migrate-up` / `make migrate-down`, `make compose-up` / `make compose-down`, `make logs` (логи gateway+db), `make proto` (генерация из `.proto`).

### Отдельная сборка образов (без compose)

```bash
docker build -t cashcraft-ledger ./ledger       # gRPC-сервер
docker build -t cashcraft-gateway ./gateway      # HTTP API
```

## Запуск без Docker (локально)

Нужны поднятая БД и примененные миграции (можно `docker compose up -d db` + goose), затем:

```bash
cd cashcraft

# терминал 1 — Ledger gRPC-сервер (:50051)
export DATABASE_URL="postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable"
export REDIS_ADDR="localhost:6379"
go run ./ledger/cmd/server

# терминал 2 — Gateway (HTTP :8080), gRPC-клиент Ledger
export LEDGER_ADDR="localhost:50051"
go run ./gateway
```

При старте оба сервиса логируют подключение:

```
Ledger: подключение к PostgreSQL установлено (postgres://postgres:****@localhost:5432/cashapp?sslmode=disable)
Ledger: gRPC-сервер слушает 0.0.0.0:50051
Gateway запущен на :8080, Ledger по gRPC: localhost:50051
```

- Если PostgreSQL недоступен - процесс завершается с понятным сообщением.
- Если Redis недоступен - сервис продолжает работу без кеша.

> CLI `go run ./ledger/cmd/ledger` (наполнение бюджетов из `budgets.json` и печать состояния) доступен для локальной отладки.

## Доступные эндпоинты

- GET /ping — проверка доступности
- POST /api/transactions — создать транзакцию
- POST /api/transactions/bulk — пакетный импорт (конкурентно, пул воркеров)
- GET /api/transactions — список транзакций
- POST /api/budgets — создать/перезаписать бюджет
- GET /api/budgets — список бюджетов
- GET /api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD — отчет `SUM(amount)` по категориям; параметры `from`, `to` (по умолчанию — текущий месяц)

## Примеры cURL для проверки работы API

```bash
BASE=http://localhost:8080
```

- создание бюджета с пустой категорией: 400 + ```{"error":"категория не может быть пустой"}```

```bash
curl -i -X POST $BASE/api/budgets \
  -H 'Content-Type: application/json' \
  -d '{"category":"","limit":5000,"period":"месяц"}'
```

- список бюджетов: 200 + ```[...]```

```bash
curl -s $BASE/api/budgets
```

- успешная транзакция: 201 + ```{"id":1,...}```

```bash
curl -i -X POST $BASE/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":500,"category":"еда","description":"ресторан","date":"2026-09-25"}'
```

- транзакция с отрицательной суммой: 400 + ```{"error":"сумма транзакции не может быть отрицательной: -1.00"}```

```bash
curl -i -X POST $BASE/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":-1,"category":"еда","description":"кафе","date":"2026-09-25"}'
```

- транзакция с превышением бюджета: 409 + ```{"error":"бюджет превышен"}```

```bash
curl -i -X POST $BASE/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":99999,"category":"еда","description":"магазин","date":"2026-09-25"}'
```

- список транзакций: 200 + ```[...]```

```bash
curl -s $BASE/api/transactions
```

- успешное создание бюджета: 201 + ```{...}```
```bash
curl -i -X POST $BASE/api/budgets \
  -H 'Content-Type: application/json' \
  -d '{"category":"еда","limit":5000,"period":"месяц"}'
```

- некорректный JSON: 400 + ```{"error":"некорректный JSON: ..."}```
```bash
curl -i -X POST $BASE/api/transactions \
  -H 'Content-Type: application/json' \
  -d '{"amount":}'
```

### Пакетный импорт транзакций

```
POST /api/transactions/bulk?workers=4
```

Ledger импортирует транзакции конкурентно (`jobs → пул воркеров → results`, координация через `sync.WaitGroup`) и возвращает сводку. Ответ `200 OK`, даже если часть элементов отклонена; поле `errors` содержит индексы исходных элементов и причины.

**`workers`** (query, необязательный) — число воркеров. По умолчанию `4` (константа `defaultBulkWorkers` в сервисе), максимум `32`; некорректное значение игнорируется.

```bash
curl -s -X POST "$BASE/api/transactions/bulk?workers=4" \
  -H 'Content-Type: application/json' \
  -d '[
    {"amount":1000,"category":"еда","description":"a","date":"2026-09-19"},
    {"amount":-5,"category":"еда","description":"b","date":"2026-09-19"},
    {"amount":100,"category":"","description":"c","date":"2026-09-20"}
  ]'
```

```json
{
  "accepted": 1,
  "rejected": 2,
  "errors": [
    {"index": 1, "error": "сумма транзакции не может быть отрицательной: -5.00"},
    {"index": 2, "error": "категория не может быть пустой"}
  ]
}
```

### Отчет по категориям

```
GET /api/reports/summary?from=YYYY-MM-DD&to=YYYY-MM-DD
```

Ответ - JSON-объект «категория → сумма расходов за период»:

```bash
curl -s "$BASE/api/reports/summary?from=2026-09-01&to=2026-09-30"
```

```json
{"еда":1234.56,"транспорт":789.00}
```

Суммы по категориям считаются конкурентно (горутина на категорию, координация через `sync.WaitGroup`); расчет использует `ctx` запроса, поэтому таймаут/отмена прерывают SQL. Во время расчета в лог пишется легкий heartbeat (раз в ~400 мс), если он длится дольше тика. Результат кэшируется в Redis на 30 секунд.

Ошибки отчета: некорректная дата — `400`; превышение таймаута/отмена — `504`.

### Эффект кеша Redis

Два одинаковых запроса отчета подряд: первый считается в БД и кладётся в Redis, второй возвращается из кеша (TTL 30 секунд).

```bash
curl -s "$BASE/api/reports/summary?from=2026-09-01&to=2026-09-30"   # cache miss -> set
curl -s "$BASE/api/reports/summary?from=2026-09-01&to=2026-09-30"   # cache hit
```

В логах Ledger:

```
Ledger: отчет report:summary:2026-09-01:2026-09-30 — cache miss -> set (TTL 30s)
Ledger: отчет report:summary:2026-09-01:2026-09-30 — cache hit
```

## Таймауты запросов

Каждый HTTP-запрос к Gateway обрабатывается под `context.WithTimeout` (middleware). Контекст пробрасывается во все обращения к БД, поэтому при истечении таймаута SQL-операции прерываются.

- **Значение по умолчанию:** `2s` (константа `defaultRequestTimeout` в `gateway/internal/api/middleware.go`).
- **Как изменить timeout:** переменная окружения `GATEWAY_TIMEOUT` в формате `time.Duration` - например, `GATEWAY_TIMEOUT=5s` или `GATEWAY_TIMEOUT=500ms`. Некорректное значение игнорируется (берется значение по умолчанию).
- **При превышении API вернет** `504 Gateway Timeout` и JSON `{"error":"превышен таймаут обработки запроса"}`.

```bash
GATEWAY_TIMEOUT=1ms go run ./gateway
curl -i "$BASE/api/transactions"      # 504 {"error":"превышен таймаут обработки запроса"}
```

## Тесты

- `ledger/internal/domain/entity_test.go` - валидация сущностей (`Transaction.Validate()`, `Budget.Validate()`)
- `ledger/internal/service/service_test.go` - бизнес-правило бюджета и отчет на фейковых репозиториях (in-memory)
- `ledger/internal/repository/pg/pg_test.go` - репозитории на реальном PostgreSQL
- `gateway/internal/api/handlers_test.go` - HTTP-контракт через фейковый `ledger.Service` (`httptest`)

Юнит-тесты валидации работают без инфраструктуры.
Тесты, которым нужна БД, автоматически пропускаются, если PostgreSQL недоступен.

## Инструкция по запуску тестов

```bash
cd cashcraft

# все тесты
go test ./ledger/... ./gateway/...

# подробный вывод
go test -v ./ledger/... ./gateway/...

# запустить тесты и сформировать покрытие
go test ./ledger/... ./gateway/... -cover -coverprofile=cover.out
go tool cover -html=cover.out -o cover.html
```

Ожидаемый вывод:

```
ok      ledger/internal/domain
ok      ledger/internal/repository/pg
ok      ledger/internal/service
ok      gateway/internal/api
```

## Покрытие тестами

- `ledger/internal/domain/entity_test.go` - 82.4%
- `ledger/internal/grpcserver/server_test.go` - 80.4%%
- `ledger/internal/service/service_test.go` - 82.1%
- `ledger/internal/repository/pg/pg_test.go` - 81.9%
- `gateway/internal/api/handlers_test.go` - 81.7%
