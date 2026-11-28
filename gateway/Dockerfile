# Контекст сборки - корень репозитория (каталог app/), а не ./gateway:
# модуль gateway использует ledger, поэтому исходники ledger должны быть в контексте
# Локально:
# docker build -f gateway/Dockerfile -t cashcraft-gateway .
# docker run --rm -p 8080:8080 -e DATABASE_URL=... cashcraft-gateway

# builder
FROM golang:1.21-alpine AS builder
WORKDIR /src
ENV GOFLAGS=-mod=mod

# Файлы модулей
COPY ledger/go.mod ledger/
COPY gateway/go.mod gateway/
RUN cd gateway && go mod download

# Исходники обоих модулей и сборка статического бинаря
COPY ledger/ ledger/
COPY gateway/ gateway/
RUN cd gateway && CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/gateway .

# runner
FROM alpine:latest AS runner
WORKDIR /app
COPY --from=builder /out/gateway /app/gateway
EXPOSE 8080
CMD ["/app/gateway"]
