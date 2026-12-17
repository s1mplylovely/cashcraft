// gRPC-сервер бизнес-логики
package main

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"google.golang.org/grpc"

	"ledger/internal/app"
	"ledger/internal/grpcserver"
	"ledger/internal/metrics"
	"ledger/internal/service"
	ledgerv1 "ledger/proto/ledger/v1"
)

func main() {
	ctx := context.Background()

	cacheMetrics := metrics.NewCache(service.CacheReport, service.CacheBudgets)

	// Фабрика: конфиг из env, подключение к БД (+ Redis), сборка сервиса
	svc, closeFn, err := app.New(ctx, app.WithCacheMetrics(cacheMetrics))
	if err != nil {
		log.Fatalf("Ledger: не удалось инициализировать сервис: %v", err)
	}
	defer closeFn()

	// метрики Prometheus на отдельном HTTP-порту
	metricsAddr := "0.0.0.0:" + getenv("METRICS_PORT", "9090")
	mux := http.NewServeMux()
	mux.Handle("/metrics", cacheMetrics.Handler())
	metricsSrv := &http.Server{Addr: metricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("Ledger: метрики на http://%s/metrics", metricsAddr)
		if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Ledger: HTTP-сервер метрик остановлен: %v", err)
		}
	}()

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
