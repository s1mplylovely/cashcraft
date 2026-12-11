// gRPC-сервер бизнес-логики
package main

import (
	"context"
	"log"
	"net"
	"os"

	"google.golang.org/grpc"

	"ledger/internal/app"
	"ledger/internal/grpcserver"
	ledgerv1 "ledger/proto/ledger/v1"
)

func main() {
	ctx := context.Background()

	// Фабрика: конфиг из env, подключение к БД (+ Redis), сборка сервиса
	svc, closeFn, err := app.New(ctx)
	if err != nil {
		log.Fatalf("Ledger: не удалось инициализировать сервис: %v", err)
	}
	defer closeFn()

	port := getenv("GRPC_PORT", "50051")
	addr := "0.0.0.0:" + port

	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Ledger: не удалось слушать %s: %v", addr, err)
	}

	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(grpcserver.UserIDInterceptor))
	ledgerv1.RegisterLedgerServiceServer(grpcServer, grpcserver.New(svc))

	log.Printf("Ledger: gRPC-сервер слушает %s", addr)
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("Ledger: gRPC-сервер остановлен: %v", err)
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
