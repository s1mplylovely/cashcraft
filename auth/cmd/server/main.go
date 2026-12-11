// процесс Auth: gRPC-сервер регистрации/логина и выпуска JWT
package main

import (
	"context"
	"database/sql"
	"log"
	"net"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"google.golang.org/grpc"

	"auth/internal/config"
	"auth/internal/grpcserver"
	"auth/internal/service"
	"auth/internal/store"
	authv1 "auth/proto/auth/v1"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Auth: конфигурация: %v", err)
	}

	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Auth: sql.Open: %v", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		log.Fatalf("Auth: не удалось подключиться к PostgreSQL: %v", err)
	}
	log.Printf("Auth: подключение к PostgreSQL установлено")

	svc := service.New(store.New(db), cfg.JWTSecret, cfg.JWTTTL)

	addr := "0.0.0.0:" + cfg.GRPCPort
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Auth: не удалось слушать %s: %v", addr, err)
	}

	grpcServer := grpc.NewServer()
	authv1.RegisterAuthServiceServer(grpcServer, grpcserver.New(svc))

	log.Printf("Auth: gRPC-сервер слушает %s", addr)
	if err := grpcServer.Serve(lis); err != nil {
		log.Fatalf("Auth: gRPC-сервер остановлен: %v", err)
	}
}
