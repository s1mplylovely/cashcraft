package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/golang-jwt/jwt/v5"
	"google.golang.org/grpc/metadata"
)

type userIDKey struct{}

// ключ gRPC-метаданных с идентификатором пользователя
const userIDMetadataKey = "x-user-id"

// HTTP-заголовок, в котором клиент (Apps Script) явно передает id пользователя
const userIDHeader = "X-User-Id"

// проверяет подпись (HS256) и срок действия токена и возвращает subject
func parseJWT(secret, tokenString string) (subject string, err error) {
	var claims jwt.RegisteredClaims
	_, err = jwt.ParseWithClaims(tokenString, &claims, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, jwt.ErrSignatureInvalid
		}
		return []byte(secret), nil
	})
	if err != nil {
		return "", err
	}
	return claims.Subject, nil
}

// проверяет Authorization: Bearer <token> (401 без валидного токена)
func JWTMiddleware(secret string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			authz := r.Header.Get("Authorization")
			token := strings.TrimPrefix(authz, "Bearer ")
			if token == "" || token == authz {
				writeError(w, http.StatusUnauthorized, "требуется авторизация (Bearer token)")
				return
			}
			subject, err := parseJWT(secret, token)
			if err != nil || subject == "" {
				writeError(w, http.StatusUnauthorized, "недействительный токен")
				return
			}
			// если клиент явно прислал X-User-Id, он обязан совпадать с subject
			// токена — иначе нельзя читать/писать данные чужого пользователя
			if hdr := r.Header.Get(userIDHeader); hdr != "" && hdr != subject {
				writeError(w, http.StatusUnauthorized, "X-User-Id не совпадает с токеном")
				return
			}
			// subject (id пользователя) кладется в контекст для передачи в Ledger
			ctx := context.WithValue(r.Context(), userIDKey{}, subject)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// возвращает контекст с gRPC-метаданными x-user-id для вызовов Ledger
func ledgerCtx(r *http.Request) context.Context {
	userID, _ := r.Context().Value(userIDKey{}).(string)
	return metadata.AppendToOutgoingContext(r.Context(), userIDMetadataKey, userID)
}
