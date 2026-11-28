# Контекст сборки — каталог ./ledger (модуль самодостаточен):
# docker build -t cashcraft-ledger ./ledger
# docker run --rm -e DATABASE_URL=... cashcraft-ledger

# builder
FROM golang:1.21-alpine AS builder
WORKDIR /src
ENV GOFLAGS=-mod=mod

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/ledger ./cmd/ledger

# runner
FROM alpine:latest AS runner
WORKDIR /app
COPY --from=builder /out/ledger /app/ledger
COPY --from=builder /src/budgets.json /app/ledger/budgets.json
CMD ["/app/ledger"]
