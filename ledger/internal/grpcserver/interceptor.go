package grpcserver

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"ledger/internal/userctx"
)

// ключ gRPC-метаданных с идентификатором пользователя, который Gateway извлекает из JWT
const UserIDMetadataKey = "x-user-id"

// извлекает идентификатор пользователя из метаданных запроса и кладет его в context
func UserIDInterceptor(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
	if md, ok := metadata.FromIncomingContext(ctx); ok {
		if vals := md.Get(UserIDMetadataKey); len(vals) > 0 && vals[0] != "" {
			return handler(userctx.WithUserID(ctx, vals[0]), req)
		}
	}
	// без идентификатора возвращает Unauthenticated
	return nil, status.Error(codes.Unauthenticated, "отсутствует идентификатор пользователя")
}
