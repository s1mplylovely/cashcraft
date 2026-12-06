# Локально: docker build -t cashcraft-ledger ./ledger

# builder
FROM golang:1.22-alpine AS builder
WORKDIR /src
ENV GOFLAGS=-mod=mod

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/ledger ./cmd/server

# runner
FROM alpine:latest AS runner
WORKDIR /app
COPY --from=builder /out/ledger /app/ledger
EXPOSE 50051
CMD ["/app/ledger"]
