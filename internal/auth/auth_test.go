package auth_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

const secret = "test-secret-that-is-long-enough-32b"

func newService(t *testing.T) (*auth.Service, *auth.TokenManager) {
	t.Helper()

	tokens, err := auth.NewTokenManager(secret, time.Hour)
	require.NoError(t, err)
	return auth.NewService(memory.NewUserRepository(), tokens), tokens
}

func TestService_Register(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		credentials auth.Credentials
		wantErr     error
	}{
		{name: "valid user", credentials: auth.Credentials{Login: "anna", Password: "correct-horse"}},
		{name: "login is trimmed", credentials: auth.Credentials{Login: "  anna  ", Password: "correct-horse"}},
		{name: "short login", credentials: auth.Credentials{Login: "an", Password: "correct-horse"}, wantErr: auth.ErrInvalidUser},
		{name: "two cyrillic letters are still two characters", credentials: auth.Credentials{Login: "Ян", Password: "correct-horse"}, wantErr: auth.ErrInvalidUser},
		{name: "blank login", credentials: auth.Credentials{Login: "     ", Password: "correct-horse"}, wantErr: auth.ErrInvalidUser},
		{name: "long login", credentials: auth.Credentials{Login: strings.Repeat("a", 65), Password: "correct-horse"}, wantErr: auth.ErrInvalidUser},
		{name: "short password", credentials: auth.Credentials{Login: "anna", Password: "short"}, wantErr: auth.ErrInvalidUser},
		{name: "six cyrillic letters are six characters, not twelve bytes", credentials: auth.Credentials{Login: "anna", Password: "пароль"}, wantErr: auth.ErrInvalidUser},
		{name: "eight cyrillic letters are enough", credentials: auth.Credentials{Login: "anna", Password: "парольчк"}},
		{name: "password at bcrypt limit", credentials: auth.Credentials{Login: "anna", Password: strings.Repeat("p", 72)}},
		{name: "password above bcrypt limit", credentials: auth.Credentials{Login: "anna", Password: strings.Repeat("p", 73)}, wantErr: auth.ErrInvalidUser},
		{name: "bcrypt limit is counted in bytes", credentials: auth.Credentials{Login: "anna", Password: strings.Repeat("я", 37)}, wantErr: auth.ErrInvalidUser},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, _ := newService(t)

			user, err := svc.Register(context.Background(), tt.credentials)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, int64(1), user.ID)
			assert.Equal(t, "anna", user.Login)
			assert.Equal(t, auth.RoleCustomer, user.Role)
			assert.NotEqual(t, tt.credentials.Password, user.PasswordHash)
		})
	}
}

func TestService_Register_DuplicateLogin(t *testing.T) {
	t.Parallel()

	svc, _ := newService(t)
	credentials := auth.Credentials{Login: "anna", Password: "correct-horse"}
	_, err := svc.Register(context.Background(), credentials)
	require.NoError(t, err)

	_, err = svc.Register(context.Background(), credentials)

	require.ErrorIs(t, err, auth.ErrLoginTaken)
}

func TestService_Login(t *testing.T) {
	t.Parallel()

	svc, tokens := newService(t)
	user, err := svc.Register(context.Background(), auth.Credentials{Login: "anna", Password: "correct-horse"})
	require.NoError(t, err)

	tests := []struct {
		name        string
		credentials auth.Credentials
		wantErr     error
	}{
		{name: "correct password", credentials: auth.Credentials{Login: "anna", Password: "correct-horse"}},
		{name: "wrong password", credentials: auth.Credentials{Login: "anna", Password: "wrong-horse"}, wantErr: auth.ErrInvalidCredentials},
		{name: "unknown login", credentials: auth.Credentials{Login: "boris", Password: "correct-horse"}, wantErr: auth.ErrInvalidCredentials},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			token, err := svc.Login(context.Background(), tt.credentials)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Bearer", token.TokenType)
			assert.Equal(t, 3600, token.ExpiresIn)

			identity, err := tokens.Parse(token.AccessToken)
			require.NoError(t, err)
			assert.Equal(t, auth.Identity{UserID: user.ID, Role: auth.RoleCustomer}, identity)
		})
	}
}

func TestService_Login_UnknownLoginTakesAsLongAsWrongPassword(t *testing.T) {
	svc, _ := newService(t)
	_, err := svc.Register(context.Background(), auth.Credentials{Login: "anna", Password: "correct-horse"})
	require.NoError(t, err)
	_, err = svc.Login(context.Background(), auth.Credentials{Login: "boris", Password: "correct-horse"})
	require.ErrorIs(t, err, auth.ErrInvalidCredentials)

	started := time.Now()
	_, wrongPasswordErr := svc.Login(context.Background(), auth.Credentials{Login: "anna", Password: "wrong-horse"})
	wrongPassword := time.Since(started)
	started = time.Now()
	_, unknownLoginErr := svc.Login(context.Background(), auth.Credentials{Login: "boris", Password: "wrong-horse"})
	unknownLogin := time.Since(started)

	require.ErrorIs(t, wrongPasswordErr, auth.ErrInvalidCredentials)
	require.ErrorIs(t, unknownLoginErr, auth.ErrInvalidCredentials)
	assert.Greater(t, unknownLogin, wrongPassword/10, "an unknown login must also be checked against a password hash")
}

func TestService_EnsureOperator(t *testing.T) {
	t.Parallel()

	operator := auth.Credentials{Login: "operator", Password: "operator-password"}

	tests := []struct {
		name    string
		before  func(t *testing.T, svc *auth.Service)
		wantErr error
	}{
		{name: "creates the operator", before: func(*testing.T, *auth.Service) {}},
		{
			name: "operator that already exists is fine",
			before: func(t *testing.T, svc *auth.Service) {
				require.NoError(t, svc.EnsureOperator(context.Background(), operator))
			},
		},
		{
			name: "login taken by a customer is an error",
			before: func(t *testing.T, svc *auth.Service) {
				_, err := svc.Register(context.Background(), operator)
				require.NoError(t, err)
			},
			wantErr: auth.ErrLoginTaken,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, tokens := newService(t)
			tt.before(t, svc)

			err := svc.EnsureOperator(context.Background(), operator)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			token, err := svc.Login(context.Background(), operator)
			require.NoError(t, err)
			identity, err := tokens.Parse(token.AccessToken)
			require.NoError(t, err)
			assert.Equal(t, auth.RoleOperator, identity.Role)
		})
	}
}

func TestTokenManager_Parse_Rejects(t *testing.T) {
	t.Parallel()

	tokens, err := auth.NewTokenManager(secret, time.Hour)
	require.NoError(t, err)
	user := auth.User{ID: 7, Role: auth.RoleCustomer}

	valid, err := tokens.Issue(user, time.Now())
	require.NoError(t, err)
	expired, err := tokens.Issue(user, time.Now().Add(-2*time.Hour))
	require.NoError(t, err)

	otherKey, err := auth.NewTokenManager(strings.Repeat("x", 32), time.Hour)
	require.NoError(t, err)
	foreign, err := otherKey.Issue(user, time.Now())
	require.NoError(t, err)

	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{
		"sub": "7", "role": "operator", "iss": "express-orders", "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)

	tests := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "garbage", raw: "not-a-token"},
		{name: "expired", raw: expired.AccessToken},
		{name: "signed with another key", raw: foreign.AccessToken},
		{name: "tampered payload", raw: valid.AccessToken[:len(valid.AccessToken)-4] + "AAAA"},
		{name: "algorithm none", raw: unsigned},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := tokens.Parse(tt.raw)

			require.ErrorIs(t, err, auth.ErrInvalidToken)
		})
	}
}

func TestNewTokenManager_Validates(t *testing.T) {
	t.Parallel()

	_, err := auth.NewTokenManager("short", time.Hour)
	require.Error(t, err)

	_, err = auth.NewTokenManager(secret, 0)
	require.Error(t, err)
}
