# Локально: docker build -t cashcraft-gateway ./gateway

# builder
FROM golang:1.22-alpine AS builder
WORKDIR /src
ENV GOFLAGS=-mod=mod

COPY go.mod ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build -ldflags "-s -w" -o /out/gateway .

# runner
FROM alpine:latest AS runner
WORKDIR /app
COPY --from=builder /out/gateway /app/gateway
EXPOSE 8080
CMD ["/app/gateway"]
