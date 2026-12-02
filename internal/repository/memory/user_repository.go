package memory

import (
	"context"
	"sync"

	"github.com/masesmirnov/express-orders/internal/auth"
)

type UserRepository struct {
	mu    sync.RWMutex
	users []auth.User
}

func NewUserRepository() *UserRepository {
	return &UserRepository{}
}

func (r *UserRepository) Create(_ context.Context, user auth.User) (auth.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, existing := range r.users {
		if existing.Login == user.Login {
			return auth.User{}, auth.ErrLoginTaken
		}
	}
	user.ID = int64(len(r.users) + 1)
	r.users = append(r.users, user)
	return user, nil
}

func (r *UserRepository) GetByLogin(_ context.Context, login string) (auth.User, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	for _, existing := range r.users {
		if existing.Login == login {
			return existing, nil
		}
	}
	return auth.User{}, auth.ErrUserNotFound
}
