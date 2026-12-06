package main

import (
	"log"
	"net/http"
	"os"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"gateway/internal/api"
	ledgerv1 "gateway/proto/ledger/v1"
)

func main() {
	// Адрес Ledger: ledger:50051 в compose, localhost:50051 локально
	addr := getenv("LEDGER_ADDR", "localhost:50051")

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("Gateway: не удалось создать gRPC-клиент (%s): %v", addr, err)
	}
	defer conn.Close()

	client := ledgerv1.NewLedgerServiceClient(conn)

	port := ":8080"
	log.Printf("Gateway запущен на %s, Ledger по gRPC: %s", port, addr)
	if err := http.ListenAndServe(port, api.NewRouter(client)); err != nil {
		log.Fatalf("Не удалось запустить сервер: %v", err)
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
