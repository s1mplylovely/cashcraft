package main

import (
	"log"
	"net/http"
	"os"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"gateway/internal/api"
	authv1 "gateway/proto/auth/v1"
	ledgerv1 "gateway/proto/ledger/v1"
)

func main() {
	ledgerAddr := getenv("LEDGER_ADDR", "localhost:50051")
	authAddr := getenv("AUTH_ADDR", "localhost:50052")
	jwtSecret := os.Getenv("JWT_SECRET")
	if jwtSecret == "" {
		log.Fatalf("Gateway: JWT_SECRET не задан")
	}

	ledgerConn, err := grpc.NewClient(ledgerAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Gateway: gRPC-клиент Ledger (%s): %v", ledgerAddr, err)
	}
	defer ledgerConn.Close()

	authConn, err := grpc.NewClient(authAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Gateway: gRPC-клиент Auth (%s): %v", authAddr, err)
	}
	defer authConn.Close()

	ledgerClient := ledgerv1.NewLedgerServiceClient(ledgerConn)
	authClient := authv1.NewAuthServiceClient(authConn)

	port := ":8080"
	log.Printf("Gateway запущен на %s (Ledger: %s, Auth: %s)", port, ledgerAddr, authAddr)
	if err := http.ListenAndServe(port, api.NewRouter(ledgerClient, authClient, jwtSecret)); err != nil {
		log.Fatalf("Не удалось запустить сервер: %v", err)
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
