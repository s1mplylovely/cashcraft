# Переменные из .env
ifneq (,$(wildcard .env))
include .env
export
endif

GOOSE_DBSTRING ?= postgres://postgres:postgres@localhost:5432/cashapp?sslmode=disable
MIGRATIONS_DIR := ledger/migrations
PROTO := proto/ledger/v1/ledger.proto

.PHONY: build test proto migrate-up migrate-down compose-up compose-down logs

## сборка бинарей Gateway и Ledger
build:
	cd gateway && go build -o ../bin/gateway .
	cd ledger  && go build -o ../bin/ledger  ./cmd/server

## запуск тестов обоих модулей
test:
	go test ./ledger/... ./gateway/...

## генерация Go-кода из .proto в оба модуля
## требуется: protoc, protoc-gen-go, protoc-gen-go-grpc
proto:
	protoc -I . \
	  --go_out=./ledger --go_opt=paths=source_relative \
	  --go-grpc_out=./ledger --go-grpc_opt=paths=source_relative \
	  $(PROTO)
	protoc -I . \
	  --go_out=./gateway --go_opt=paths=source_relative \
	  --go-grpc_out=./gateway --go-grpc_opt=paths=source_relative \
	  $(PROTO)

## применить / откатить миграции Goose
migrate-up:
	GOOSE_DRIVER=postgres GOOSE_DBSTRING="$(GOOSE_DBSTRING)" goose -dir $(MIGRATIONS_DIR) up

migrate-down:
	GOOSE_DRIVER=postgres GOOSE_DBSTRING="$(GOOSE_DBSTRING)" goose -dir $(MIGRATIONS_DIR) down

## развернуть / остановить стенд через Docker Compose
compose-up:
	docker compose up -d

compose-down:
	docker compose down

## поток логов gateway и db
logs:
	docker compose logs -f gateway db
