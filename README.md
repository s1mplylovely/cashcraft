# CashCraft

Микросервисное приложение для учета и анализа личных финансов. Приложение позволяет фиксировать личные траты и бюджеты, получать базовые отчеты и использовать Google Таблицы как UI, взаимодействуя с системой через API. Микросервисы общаются по gRPC, наружу — HTTP Gateway.

[Демонстрация работы](/Cashcraft.mp4)

### Gateway

- принимает HTTP-запросы от Google Таблиц;
- валидирует данные, проверяет JWT, преобразует запросы в gRPC-вызовы;
- отвечает клиенту результатом работы Ledger;
- [`gateway/README.md`](gateway/README.md).

### Ledger — основной бизнес-сервис

- хранит транзакции и бюджеты в PostgreSQL;
- реализует бизнес-логику: добавление транзакций, проверка бюджета, генерация отчетов, импорт и экспорт CSV;
- [`ledger/README.md`](ledger/README.md).

### Auth — регистрация и логин пользователей

- генерирует JWT-токены для доступа к API;
- [`auth/README.md`](auth/README.md).

### Google Таблицы (UI)

- интерфейс для пользователей;
- пользователь вносит данные (транзакции, бюджеты) напрямую в таблицу;
- Google Apps Script автоматически вызывает публичное API Gateway для записи данных;
- отчеты от Ledger могут выгружаться обратно в таблицу;
- [пример Google Таблицы, настроенной для работы с API](https://docs.google.com/spreadsheets/d/1dNgk9BsrKXUl9TgdUumgKwMWbbq-ke6vhFmzUVO7ux4/edit?usp=sharing);
- [`gsheets/README.md`](gsheets/README.md).

```
Google Таблицы (Apps Script)
        │  HTTP + JWT
        ▼
   gateway (HTTP :8080, gRPC-клиент)
        ├──gRPC(:50052)──▶  auth    (регистрация/логин, выпуск JWT)  ─▶ PostgreSQL (users)
        └──gRPC(:50051)──▶  ledger  (транзакции, бюджеты, отчеты, CSV) ─▶ PostgreSQL + Redis
```

## Документация API (Swagger)

Спецификация OpenAPI и Swagger UI встроены в бинарь (`go:embed`), без внешних Go-зависимостей:

- **Swagger UI** — `GET /docs`;
- **OpenAPI-спецификация** — `GET /openapi.yaml`.

Исходники: [`internal/api/openapi.yaml`](internal/api/openapi.yaml), [`internal/api/swagger.html`](internal/api/swagger.html).

## Требования

- Docker + Docker Compose
- [goose](https://github.com/pressly/goose) для миграций:
  `go install github.com/pressly/goose/v3/cmd/goose@latest`
- Go 1.22+ и `protoc` + плагины — только для локальной сборки/тестов и генерации proto (директива `go 1.22.7`, образ сборки `golang:1.22-alpine`)

## Переменные окружения

Все настройки берутся из `.env` (скопируйте из `.env.example`). `docker-compose.yml` читает их через интерполяцию `${VAR}`.

| Переменная     | По умолчанию | Назначение                       |
|----------------|--------------|----------------------------------|
| `GOOSE_DBSTRING`  | `postgres://…@localhost:5432/cashapp?sslmode=disable`| DSN миграций goose **с хоста** |
| `GRPC_PORT`       | `50051`                                              | порт gRPC-сервера Ledger       |
| `LEDGER_ADDR`     | `ledger:50051` (локально `localhost:50051`)          | адрес Ledger для Gateway       |
| `GATEWAY_PORT`    | `8080`                                               | проброс HTTP-порта Gateway     |
| `GATEWAY_TIMEOUT` | `2s`                                                 | таймаут обработки HTTP-запроса |
| `AUTH_GRPC_PORT`  | `50052`                                              | порт gRPC-сервера Auth         |
| `AUTH_ADDR`       | `auth:50052` (локально `localhost:50052`)            | адрес Auth для Gateway         |
| `JWT_SECRET`      | —                                      | секрет подписи JWT; общий для Auth и Gateway |
| `JWT_TTL`         | `24h`                                                | срок жизни токена              |

PostgreSQL - приоритетно `DATABASE_URL`, иначе сборка DSN из частей:

| Переменная     | По умолчанию | Назначение                       |
|----------------|--------------|----------------------------------|
| `DATABASE_URL` | `postgres://postgres:postgres@db:5432/cashapp?sslmode=disable` | DSN (имеет приоритет) |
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
| `REDIS_DIAL_TIMEOUT`  | `200ms` | таймаут установки соединения (дефолт go-redis — 5s) |
| `REDIS_READ_TIMEOUT`  | `100ms` | таймаут чтения ответа (дефолт go-redis — 3s) |
| `REDIS_WRITE_TIMEOUT` | `100ms` | таймаут записи команды (дефолт go-redis — = read, 3s) |
| `REDIS_POOL_TIMEOUT`  | `100ms` | ожидание свободного соединения в пуле (дефолт — read + 1s = 4s) |
| `REDIS_MAX_RETRIES`   | `1`     | повторов после первой попытки (дефолт go-redis — 3; `0` — без повторов) |
| `CACHE_OP_TIMEOUT`    | `150ms` | общий бюджет одной операции с кешем в Ledger (Get или Set, с ретраями) |

`REDIS_ADDR=off` выключает кеш. Метрики Ledger: `METRICS_PORT` (по умолчанию `9090`).

## Генерация gRPC-кода (proto)

Контракт: [`proto/ledger/v1/ledger.proto`](proto/ledger/v1/ledger.proto), [`proto/auth/v1/auth.proto`](proto/auth/v1/auth.proto).
Код генерируется в модули (`ledger/proto/...`, `gateway/proto/...`, `auth/proto/...`).

```bash
go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
make proto # protoc в модули (нужен установленный protoc)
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
make compose-up             # поднять db + redis + ledger + gateway + auth

# проверки:
curl http://localhost:8080/ping           # {"status":"pong"}
curl http://localhost:8080/api/transactions
```

Цели Makefile: `make build` (бинари gateway+ledger+auth), `make test`, `make migrate-up` / `make migrate-down`, `make compose-up` / `make compose-down`, `make logs` (логи gateway+db), `make proto` (генерация из `.proto`).

### Отдельная сборка образов (без compose)

```bash
docker build -t cashcraft-ledger ./ledger       # gRPC-сервер
docker build -t cashcraft-auth ./auth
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

# терминал 2 — Auth
export DATABASE_URL="postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable"
export JWT_SECRET="secret"
go run ./auth

# терминал 3 — Gateway (HTTP :8080), gRPC-клиент Ledger
export LEDGER_ADDR="localhost:50051"
export AUTH_ADDR="localhost:50052"
export JWT_SECRET="secret"
go run ./gateway
```

При старте сервисы логируют подключение:

```
Ledger: подключение к PostgreSQL установлено (postgres://postgres:****@localhost:5432/cashapp?sslmode=disable)
Ledger: подключение к Redis установлено (addr=redis:6379, db=0, dial=200ms, read=100ms, write=100ms, retries=1)
Ledger: метрики на http://0.0.0.0:9090/metrics
Ledger: gRPC-сервер слушает 0.0.0.0:50051
Auth: подключение к PostgreSQL установлено
Auth: gRPC-сервер слушает 0.0.0.0:50052
Gateway запущен на :8080, Ledger по gRPC: localhost:50051
```

- Если PostgreSQL недоступен - процесс завершается с понятным сообщением.
- Если Redis недоступен (при старте или позже) - сервис продолжает работу напрямую с БД; клиент переподключается сам, и кеш снова начинает работать, когда Redis вернется.

## Доступные эндпоинты

Публичные (без JWT):

| Метод | Путь              | Описание                     |
|-------|-------------------|------------------------------|
| GET   | `/ping`           | проверка доступности          |
| POST  | `/auth/register`  | регистрация, возвращает токен |
| POST  | `/auth/login`     | логин, возвращает токен       |

Прикладные (требуют `Authorization: Bearer <token>`):

| Метод | Путь                             | Описание                                   |
|-------|----------------------------------|--------------------------------------------|
| POST  | `/api/budgets`                   | создать/перезаписать бюджет (UPSERT)       |
| GET   | `/api/budgets`                   | список бюджетов                            |
| POST  | `/api/transactions`              | создать транзакцию (проверка лимита)        |
| GET   | `/api/transactions`              | список транзакций                          |
| POST  | `/api/transactions/bulk`         | пакетный импорт (конкурентно, пул воркеров) |
| GET   | `/api/transactions/export.csv`   | экспорт транзакций в CSV                    |
| POST  | `/api/transactions/import.csv`   | импорт транзакций из CSV (отчет об ошибках) |
| GET   | `/api/reports/summary`           | отчет: траты/лимит/% по категориям, итог    |

## Примеры cURL для проверки работы API

Все `/api/*` требуют JWT (`Authorization: Bearer <token>`). Публичны только `/ping`, `/auth/register`, `/auth/login`.

### 1. Аутентификация (JWT)

```bash
BASE=http://localhost:8080

# регистрация -> 201 {"token":"..."}
curl -s -X POST $BASE/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"user@example.com","password":"secret1"}'

# логин -> 200 {"token":"..."}; сохраняем токен в переменную
TOKEN=$(curl -s -X POST $BASE/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"user@example.com","password":"secret1"}' | jq -r .token)

# без токена прикладной эндпоинт -> 401
curl -s -o /dev/null -w '%{http_code}\n' $BASE/api/transactions           # 401
```

Ошибки Auth: email занят → `409`; неверные данные → `401`; короткий пароль/пустой email → `400`.

### 2. Защищенные вызовы (с токеном)

```bash
AUTH="Authorization: Bearer $TOKEN"

# создать бюджет категории "еда": 5000 за месяц -> 201
curl -s -X POST $BASE/api/budgets -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"category":"еда","limit":5000,"period":"месяц"}'

# создание бюджета с пустой категорией -> 400 + {"error":"категория не может быть пустой"}
curl -i -X POST $BASE/api/budgets -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"category":"","limit":5000,"period":"месяц"}'

# транзакция в пределах лимита -> 201
curl -s -X POST $BASE/api/transactions -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"amount":1500.50,"category":"еда","description":"Пятёрочка","date":"2026-09-19"}'

# транзакция с отрицательной суммой -> 400 + {"error":"сумма транзакции не может быть отрицательной: -1.00"}
curl -i -X POST $BASE/api/transactions -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"amount":-1,"category":"еда","description":"кафе","date":"2026-09-25"}'

# список транзакций -> 200 + [ ... ]
curl -s $BASE/api/transactions -H "$AUTH"

# транзакция с превышением бюджета -> 409 {"error":"бюджет превышен"}
curl -s -X POST $BASE/api/transactions -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"amount":4000,"category":"еда","date":"2026-09-21"}'

# некорректный JSON: 400 + {"error":"некорректный JSON: ..."}
curl -i -X POST $BASE/api/transactions -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"amount":}'
```

### 3. Импорт / экспорт CSV

```bash
# экспорт в CSV (id,amount,category,description,date)
curl -s $BASE/api/transactions/export.csv -H "$AUTH" -o transactions.csv

# импорт из CSV (заголовок amount,category,description,date); невалидные строки
# попадают в errors по индексу строки данных -> 200 со сводкой
curl -s -X POST $BASE/api/transactions/import.csv -H "$AUTH" \
  -H 'Content-Type: text/csv' --data-binary $'amount,category,description,date\n200,транспорт,такси,2026-09-20\nbad,еда,x,2026-09-20\n'
# {"accepted":1,"rejected":1,"errors":[{"index":1,"error":"некорректная сумма: bad"}]}
```

### Пакетный импорт транзакций

```
POST /api/transactions/bulk?workers=4
```

Ledger импортирует транзакции конкурентно (`jobs → пул воркеров → results`, координация через `sync.WaitGroup`) и возвращает сводку. Ответ `200 OK`, даже если часть элементов отклонена; поле `errors` содержит индексы исходных элементов и причины.

**`workers`** (query, необязательный) — число воркеров. По умолчанию `4` (константа `defaultBulkWorkers` в сервисе), максимум `32`; некорректное значение игнорируется.

```bash
curl -s -X POST "$BASE/api/transactions/bulk?workers=4" -H "$AUTH" \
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

Параметры `from`/`to` — границы интервала (по умолчанию — текущий месяц).
Ответ — траты по категориям, лимит и процент выполнения бюджета, общий итог:

```bash
curl -s "$BASE/api/reports/summary?from=2026-09-01&to=2026-09-30" -H "$AUTH"
```

```json
{
  "total": 2300.50,
  "categories": [
    {"category":"еда","spent":2000.50,"limit":5000,"percent":40.01},
    {"category":"транспорт","spent":300,"limit":0,"percent":0}
  ]
}
```

Отчет читается в одной транзакции `REPEATABLE READ READ ONLY`: версия данных пользователя, бюджеты и суммы по категориям (один запрос `GROUP BY`) берутся из одного снимка, поэтому отчет согласован и при параллельных записях. Расчет использует `ctx` запроса, поэтому таймаут/отмена прерывают SQL. Во время расчета в лог пишется heartbeat (раз в ~400 мс), если он длится дольше тика. Результат кэшируется в Redis.

Ошибки отчета: некорректная дата — `400`; превышение таймаута/отмена — `504`.

### Кеш Redis

Кешируются отчет (`GET /api/reports/summary`) и список бюджетов (`GET /api/budgets`).

- Инвалидация через версию пользователя

В таблице `user_data_versions` у каждого пользователя есть счетчик `version`. Он увеличивается в той же транзакции БД, что и запись (`AddTransaction`, `SetBudget`, каждая строка `BulkImport`/импорта CSV), и входит в ключ кеша:

```
report:summary:<user>:v<version>:<from>:<to>
budgets:<user>:v<version>
```

Чтение: короткий запрос версии → `GET` по ключу с этой версией → при промахе расчет в снимке БД и `SET` под версией этого снимка. После коммита записи все чтения идут по новому ключу — пользователь сразу видит свежие данные. Старые ключи никто не читает, они истекают по TTL (10 минут). Запись одного пользователя не трогает кеш других. Отклоненная запись (превышен бюджет) откатывается вместе с версией, кеш остается валидным.

Счетчик в БД, т.к. он атомарен с самой записью (не будет "данные закоммичены, `INCR` не дошел из-за сбоя Redis") и не теряется при вытеснении/рестарте Redis (иначе версия начнется с 1 и оживит старые записи). Цена - один PK-запрос в PostgreSQL на каждый hit.

- Сбои Redis

Операции кеша ограничены `CACHE_OP_TIMEOUT` (150 ms) и короткими таймаутами клиента. При ошибке или зависании `GET` запрос идет в PostgreSQL, а `SET` в этом запросе не делается.

- Метрики (Prometheus, `http://ledger:9090/metrics` внутри сети compose)

```
ledger_cache_lookups_total{cache="report|budgets",result="hit|miss|error"}
ledger_cache_writes_total{cache="report|budgets",result="ok|error"}
```

`result="error"` - ошибка/таймаут Redis или нечитаемое значение. Отмена запроса клиентом ошибкой кеша не считается. Ошибки дополнительно пишутся в лог; hit/miss в лог не пишутся.

```bash
docker compose exec ledger wget -qO- localhost:9090/metrics
```

## Таймауты запросов

Каждый HTTP-запрос к Gateway обрабатывается под `context.WithTimeout` (middleware). Контекст пробрасывается во все обращения к БД, поэтому при истечении таймаута SQL-операции прерываются.

- **Значение по умолчанию:** `2s` (константа `defaultRequestTimeout` в `gateway/internal/api/middleware.go`).
- **Как изменить timeout:** переменная окружения `GATEWAY_TIMEOUT` в формате `time.Duration` - например, `GATEWAY_TIMEOUT=5s` или `GATEWAY_TIMEOUT=500ms`. Некорректное значение игнорируется (берется значение по умолчанию).
- **При превышении API вернет** `504 Gateway Timeout` и JSON `{"error":"превышен таймаут обработки запроса"}`.

```bash
GATEWAY_TIMEOUT=1ms go run ./gateway
curl -i "$BASE/api/transactions" -H "$AUTH"     # 504 {"error":"превышен таймаут обработки запроса"}
```

## Google Таблицы (UI)

Apps Script вызывает публичное API Gateway: пользователь вносит транзакции в лист, скрипт шлет их в `/api/transactions`, а отчет из `/api/reports/summary` выгружается обратно в лист. Скрипт сам получает JWT через `/auth/login` и кеширует его. Код — [`gsheets/Code.gs`](gsheets/Code.gs), шаги подключения и две операции (создать транзакцию / загрузить отчет) — [`gsheets/README.md`](gsheets/README.md).

## Развертывание на VM (публичный адрес)

Пошаговый чек-лист публикации стенда на виртуальной машине (SSH, Docker, фаервол, миграции, запуск, проверка извне) — [`gateway/README_DEPLOY.md`](gateway/README_DEPLOY.md).

## Тесты

| Файл | Пакет | Что проверяет | Нужна БД? |
|------|-------|---------------|-----------|
| `ledger/internal/domain/entity_test.go` | `domain` | валидация сущностей (`Transaction.Validate()`, `Budget.Validate()`) | нет |
| `ledger/internal/service/service_test.go` | `service` | бизнес-правило бюджета, отчет и изоляция по пользователям на фейковых репозиториях | нет |
| `ledger/internal/service/cache_test.go` | `service` | логика кеша на in-memory кеше: hit/miss, инвалидация после записей, изоляция, ошибки/зависание кеша, метрики | нет |
| `ledger/internal/cache/redis_test.go` | `cache` | реальный Redis (Testcontainers): hit, miss, TTL, инвалидация, изоляция пользователей, остановленный и зависший (`CLIENT PAUSE`) Redis, поведение дефолтов go-redis | Docker (иначе `SKIP`) |
| `ledger/internal/metrics/cache_test.go` | `metrics` | счетчики и формат `/metrics` | нет |
| `ledger/internal/repository/pg/pg_test.go` | `pg` | SQL репозиториев, версия, снимок отчета, атомарность лимита при конкурентных записях и `BulkImport` | да (иначе `SKIP`) |
| `gateway/internal/api/handlers_test.go` | `api` | HTTP-контракт через фейковый `ledger.Service` (`httptest`) | нет |
| `ledger/internal/assert`, `gateway/internal/assert` | `assert` | минимальный помощник в стиле `testify/assert` | — |

Юнит-тесты валидации работают без инфраструктуры.
Тесты, которым нужна БД, автоматически пропускаются, если PostgreSQL недоступен.
Тесты на Testcontainers пропускаются без Docker и в режиме `go test -short`. Первый прогон скачивает образ `redis:7-alpine`.
Таблицы перед каждым тестом очищаются (`TRUNCATE`).

### Инструкция по запуску тестов

#### Требования

- Go 1.22+ (в проекте директива `go 1.22.7`).
- Для прогона `pg`-тестов — PostgreSQL в Docker. Используется `DATABASE_URL`.

Перед первым запуском подтяните зависимости; для `pg`-тестов поднимите контейнер и примените миграции:

```bash
cd cashcraft
go work sync
docker compose up -d # postgres (:5432) + redis (:6379)
export GOOSE_DRIVER=postgres GOOSE_DBSTRING="postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable"
goose -dir ledger/migrations up
```

#### Запуск

```bash
cd cashcraft

# все тесты (pg-тест пропустится, если нет БД)
go test ./ledger/... ./gateway/...

# подробный вывод (виден каждый t.Run и SKIP)
go test -v ./ledger/... ./gateway/...

# с детектором гонок
go test -race ./ledger/... ./gateway/...

# запустить тесты и сформировать покрытие
go test ./ledger/... ./gateway/... -cover -coverprofile=cover.out
go tool cover -html=cover.out -o cover.html
```

Ожидаемый вывод:

```
ok      ledger/internal/cache
ok      ledger/internal/domain
ok      ledger/internal/grpcserver
ok      ledger/internal/metrics
ok      ledger/internal/repository/pg
ok      ledger/internal/service
ok      gateway/internal/api
```

### Покрытие тестами

- `ledger/internal/domain/entity_test.go` - 96.7%
- `ledger/internal/grpcserver/server_test.go` - 75.5%
- `ledger/internal/service/service_test.go` - 88.0%
- `ledger/internal/service/cache_test.go` - 31.0%
- `ledger/internal/cache/redis_test.go` - 
- `ledger/internal/metrics/cache_test.go` - 94.3%
- `ledger/internal/repository/pg/pg_test.go` - 81.9%
- `gateway/internal/api/handlers_test.go` - 68.6%
