// Бизнес-логика Auth: регистрация и логин, выпуск JWT
package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"auth/internal/store"
	"auth/internal/token"
)

var (
	ErrEmailExists        = store.ErrEmailExists
	ErrInvalidCredentials = errors.New("неверный email или пароль")
	ErrInvalidInput       = errors.New("email обязателен, пароль не короче 6 символов")
)

type Service struct {
	store  *store.Store
	secret string
	ttl    time.Duration
}

func New(st *store.Store, secret string, ttl time.Duration) *Service {
	return &Service{store: st, secret: secret, ttl: ttl}
}

func validate(email, password string) error {
	if strings.TrimSpace(email) == "" || len(password) < 6 {
		return ErrInvalidInput
	}
	return nil
}

// создает пользователя (пароль хешируется bcrypt) и выдает JWT;
// возвращает также id созданного пользователя
func (s *Service) Register(ctx context.Context, email, password string) (string, int, error) {
	if err := validate(email, password); err != nil {
		return "", 0, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", 0, err
	}
	id, err := s.store.CreateUser(ctx, email, string(hash))
	if err != nil {
		return "", 0, err // в т.ч. ErrEmailExists
	}
	// subject токена — числовой id пользователя: по нему изолируются
	// транзакции и бюджеты в Ledger, и этот же id возвращается клиенту
	tok, err := token.Issue(s.secret, strconv.Itoa(id), s.ttl)
	return tok, id, err
}

// проверяет учетные данные и выдает JWT; возвращает также id пользователя
func (s *Service) Login(ctx context.Context, email, password string) (string, int, error) {
	if err := validate(email, password); err != nil {
		return "", 0, err
	}
	u, found, err := s.store.GetByEmail(ctx, email)
	if err != nil {
		return "", 0, err
	}
	if !found || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) != nil {
		return "", 0, ErrInvalidCredentials
	}
	// subject — тот же числовой id пользователя, что и при регистрации,
	// чтобы данные пользователя оставались в одном разделе после перелогина
	tok, err := token.Issue(s.secret, strconv.Itoa(u.ID), s.ttl)
	return tok, u.ID, err
}
