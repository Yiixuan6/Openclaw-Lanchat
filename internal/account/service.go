package account

import (
	"context"
	"errors"
	"fmt"
	"time"

	"lan-chat/internal/auth"
	"lan-chat/internal/store"
)

var ErrInvalidCredentials = errors.New("invalid username or password")

// This valid, fixed Argon2id hash is used only to equalize the expensive part
// of failed login attempts when a username does not exist. It is not a secret
// and is never accepted as an account credential.
const dummyPasswordHash = "$argon2id$v=19$m=19456,t=2,p=1$MDEyMzQ1Njc4OWFiY2RlZg$MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"

type Service struct {
	store  *store.Store
	policy store.SessionPolicy
}

type LoginResult struct {
	User        store.User
	Credentials store.SessionCredentials
	Session     store.Session
}

func NewService(dataStore *store.Store, policy store.SessionPolicy) (*Service, error) {
	if dataStore == nil {
		return nil, errors.New("store is required")
	}
	if policy.IdleTTL <= 0 || policy.AbsoluteTTL <= 0 || policy.IdleTTL > policy.AbsoluteTTL {
		return nil, errors.New("invalid session policy")
	}
	return &Service{store: dataStore, policy: policy}, nil
}

func (s *Service) CreateUser(ctx context.Context, username, password string, now time.Time) (store.User, error) {
	return s.CreateUserForDepartment(ctx, username, password, store.DepartmentMarket, now)
}

func (s *Service) CreateUserWithNickname(ctx context.Context, username, nickname, password string, now time.Time) (store.User, error) {
	return s.CreateUserForDepartmentWithNickname(ctx, username, nickname, password, store.DepartmentMarket, now)
}

func (s *Service) CreateUserForDepartment(ctx context.Context, username, password, department string, now time.Time) (store.User, error) {
	return s.CreateUserForDepartmentWithNickname(ctx, username, username, password, department, now)
}

func (s *Service) CreateUserForDepartmentWithNickname(ctx context.Context, username, nickname, password, department string, now time.Time) (store.User, error) {
	hash, err := auth.HashPassword(password)
	if err != nil {
		return store.User{}, err
	}
	return s.store.CreateUserForDepartmentWithNickname(ctx, username, nickname, hash, department, now)
}

func (s *Service) Login(ctx context.Context, username, password string, now time.Time) (LoginResult, error) {
	credentials, err := s.store.UserCredentialsByUsername(ctx, username)
	if err != nil {
		if errors.Is(err, store.ErrUserNotFound) || errors.Is(err, store.ErrInvalidUsername) {
			_, _ = auth.VerifyPassword(password, dummyPasswordHash)
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, fmt.Errorf("read login account: %w", err)
	}

	matched, err := auth.VerifyPassword(password, credentials.PasswordHash)
	if err != nil {
		return LoginResult{}, fmt.Errorf("verify stored password: %w", err)
	}
	if !matched || credentials.Disabled {
		return LoginResult{}, ErrInvalidCredentials
	}

	sessionCredentials, session, err := s.store.CreateSession(ctx, credentials.ID, s.policy, now)
	if err != nil {
		if errors.Is(err, store.ErrUserDisabled) {
			return LoginResult{}, ErrInvalidCredentials
		}
		return LoginResult{}, fmt.Errorf("create login session: %w", err)
	}
	credentials.PasswordHash = ""
	return LoginResult{User: credentials.User, Credentials: sessionCredentials, Session: session}, nil
}

func (s *Service) ResolveSession(ctx context.Context, token string, now time.Time) (store.Principal, error) {
	return s.store.ResolveSession(ctx, token, s.policy.IdleTTL, now)
}

func (s *Service) Logout(ctx context.Context, token string) error {
	return s.store.DeleteSession(ctx, token)
}

func (s *Service) ValidateCSRF(ctx context.Context, token, csrfToken string) error {
	return s.store.ValidateCSRF(ctx, token, csrfToken)
}

func (s *Service) ChangePassword(
	ctx context.Context,
	principal store.Principal,
	currentPassword string,
	newPassword string,
	now time.Time,
) error {
	credentials, err := s.store.UserCredentialsByUsername(ctx, principal.Username)
	if err != nil {
		return ErrInvalidCredentials
	}
	if credentials.ID != principal.UserID || credentials.Disabled {
		return ErrInvalidCredentials
	}
	matched, err := auth.VerifyPassword(currentPassword, credentials.PasswordHash)
	if err != nil {
		return fmt.Errorf("verify current password: %w", err)
	}
	if !matched {
		return ErrInvalidCredentials
	}
	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		return err
	}
	return s.store.ChangePasswordHash(ctx, principal.UserID, newHash, now)
}
