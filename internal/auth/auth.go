package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

type Role string

const (
	RoleCustomer Role = "customer"
	RoleOperator Role = "operator"
)

const (
	minLoginLength    = 3
	maxLoginLength    = 64
	minPasswordLength = 8
	maxPasswordLength = 72
)

var (
	ErrInvalidUser        = errors.New("invalid user")
	ErrLoginTaken         = errors.New("login is already taken")
	ErrUserNotFound       = errors.New("user not found")
	ErrInvalidCredentials = errors.New("invalid login or password")
	ErrInvalidToken       = errors.New("invalid token")
)

type User struct {
	ID           int64     `json:"id" example:"1"`
	Login        string    `json:"login" example:"anna"`
	PasswordHash string    `json:"-"`
	Role         Role      `json:"role" example:"customer"`
	CreatedAt    time.Time `json:"created_at" example:"2026-12-03T10:15:00Z"`
}

type Credentials struct {
	Login    string `json:"login" example:"anna"`
	Password string `json:"password" example:"correct-horse-battery"`
}

// Repository stores users. Create returns ErrLoginTaken for a duplicate login,
// GetByLogin returns ErrUserNotFound when there is no such user.
type Repository interface {
	Create(ctx context.Context, user User) (User, error)
	GetByLogin(ctx context.Context, login string) (User, error)
}

type Service struct {
	repository Repository
	tokens     *TokenManager
}

func NewService(repository Repository, tokens *TokenManager) *Service {
	return &Service{repository: repository, tokens: tokens}
}

func (s *Service) Register(ctx context.Context, credentials Credentials) (User, error) {
	return s.create(ctx, credentials, RoleCustomer)
}

func (s *Service) Login(ctx context.Context, credentials Credentials) (Token, error) {
	user, err := s.repository.GetByLogin(ctx, strings.TrimSpace(credentials.Login))
	if errors.Is(err, ErrUserNotFound) {
		return Token{}, ErrInvalidCredentials
	}
	if err != nil {
		return Token{}, fmt.Errorf("get user: %w", err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(credentials.Password)); err != nil {
		return Token{}, ErrInvalidCredentials
	}
	return s.tokens.Issue(user, time.Now())
}

func (s *Service) EnsureOperator(ctx context.Context, credentials Credentials) error {
	_, err := s.create(ctx, credentials, RoleOperator)
	if errors.Is(err, ErrLoginTaken) {
		return nil
	}
	return err
}

func (s *Service) create(ctx context.Context, credentials Credentials, role Role) (User, error) {
	login := strings.TrimSpace(credentials.Login)
	if length := utf8.RuneCountInString(login); length < minLoginLength || length > maxLoginLength {
		return User{}, fmt.Errorf("%w: login must be %d to %d characters long", ErrInvalidUser, minLoginLength, maxLoginLength)
	}
	if len(credentials.Password) < minPasswordLength || len(credentials.Password) > maxPasswordLength {
		return User{}, fmt.Errorf("%w: password must be %d to %d characters long", ErrInvalidUser, minPasswordLength, maxPasswordLength)
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(credentials.Password), bcrypt.DefaultCost)
	if err != nil {
		return User{}, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.repository.Create(ctx, User{
		Login:        login,
		PasswordHash: string(hash),
		Role:         role,
		CreatedAt:    time.Now().UTC().Truncate(time.Microsecond),
	})
	if err != nil {
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return user, nil
}
