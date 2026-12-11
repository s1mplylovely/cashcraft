# auth

Микросервис регистрации и логина — отдельный процесс с **gRPC-сервером** (`:50052`). Хранит пользователей в PostgreSQL (таблица `users`), пароли — как bcrypt-хеши; выпускает **JWT** (HS256).

## gRPC

Контракт — `proto/auth/v1/auth.proto`, сгенерированный код — `auth/proto/auth/v1/`.

```
service AuthService {
  rpc Register(RegisterRequest) returns (TokenResponse); // email+password -> JWT
  rpc Login(LoginRequest)       returns (TokenResponse); // email+password -> JWT
}
```

Маппинг ошибок в gRPC-статусы: email занят → `AlreadyExists`, неверные данные → `Unauthenticated`, короткий пароль/пустой email → `InvalidArgument`, прочее → `Internal`. Gateway переводит их в HTTP `409 / 401 / 400 / 500`.

## Структура

```
auth/
├── cmd/server/main.go       процесс: подключение к БД + gRPC на :GRPC_PORT
├── internal/config          конфиг из env (DATABASE_URL, JWT_SECRET, JWT_TTL, GRPC_PORT)
├── internal/store           таблица users (bcrypt-хеши)
├── internal/token           выпуск/проверка JWT (HS256)
├── internal/service         Register/Login
├── internal/grpcserver      gRPC-адаптер (AuthServiceServer)
└── proto/auth/v1            сгенерированный код
```

## Конфигурация (env)

- `JWT_SECRET` — **обязателен**, общий секрет с Gateway (тем же проверяются токены).
- `JWT_TTL` — срок жизни токена (по умолчанию `24h`).
- `DATABASE_URL` (или `DB_HOST/DB_PORT/DB_USER/DB_PASS/DB_NAME`).
- `GRPC_PORT` — по умолчанию `50052`.

Таблица `users` создается миграцией `ledger/migrations/02_users.sql`.
