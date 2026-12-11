// Переносит идентификатор пользователя (subject из JWT) через context
package userctx

import "context"

type ctxKey struct{}

// кладет идентификатор пользователя в контекст
func WithUserID(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, ctxKey{}, userID)
}

// возвращает идентификатор пользователя из контекста (пустая строка, если нет)
func UserID(ctx context.Context) string {
	if v, ok := ctx.Value(ctxKey{}).(string); ok {
		return v
	}
	return ""
}
