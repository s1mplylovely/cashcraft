# Локально: docker build -t cashcraft-auth ./auth

# builder
FROM golang:1.22-alpine AS builder
WORKDIR /src
ENV GOFLAGS=-mod=mod

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/auth ./cmd/server

# runner
FROM alpine:latest AS runner
WORKDIR /app
COPY --from=builder /out/auth /app/auth
EXPOSE 50052
CMD ["/app/auth"]
