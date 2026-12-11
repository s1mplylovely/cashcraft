// Доступ к таблице users в PostgreSQL
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"
)

var ErrEmailExists = errors.New("пользователь с таким email уже существует")

type User struct {
	ID           int
	Email        string
	PasswordHash string
}

type Store struct {
	db *sql.DB
}

func New(db *sql.DB) *Store { return &Store{db: db} }

// вставляет пользователя; при конфликте email возвращает ErrEmailExists
func (s *Store) CreateUser(ctx context.Context, email, passwordHash string) (int, error) {
	const q = `INSERT INTO users (email, password_hash) VALUES ($1, $2) RETURNING id`
	var id int
	err := s.db.QueryRowContext(ctx, q, email, passwordHash).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			return 0, ErrEmailExists
		}
		return 0, fmt.Errorf("store: создание пользователя: %w", err)
	}
	return id, nil
}

// возвращает пользователя по email (found=false, если нет)
func (s *Store) GetByEmail(ctx context.Context, email string) (User, bool, error) {
	const q = `SELECT id, email, password_hash FROM users WHERE email = $1`
	var u User
	err := s.db.QueryRowContext(ctx, q, email).Scan(&u.ID, &u.Email, &u.PasswordHash)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return User{}, false, nil
	case err != nil:
		return User{}, false, fmt.Errorf("store: выборка пользователя: %w", err)
	default:
		return u, true, nil
	}
}
