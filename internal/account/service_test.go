package account

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"lan-chat/internal/auth"
	"lan-chat/internal/store"
)

func TestLoginLifecycle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	dataStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "lan-chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = dataStore.Close() })
	service, err := NewService(dataStore, store.DefaultSessionPolicy())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	user, err := service.CreateUser(ctx, "Alice", "correct horse battery staple", now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if _, err := service.Login(ctx, "alice", "wrong password value", now); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected invalid credentials, got %v", err)
	}
	login, err := service.Login(ctx, "ALICE", "correct horse battery staple", now)
	if err != nil {
		t.Fatalf("Login: %v", err)
	}
	if login.User.ID != user.ID || login.Credentials.Token == "" || login.Credentials.CSRFToken == "" {
		t.Fatalf("unexpected login result: %+v", login)
	}
	principal, err := service.ResolveSession(ctx, login.Credentials.Token, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("ResolveSession: %v", err)
	}
	if principal.UserID != user.ID || principal.Username != "alice" {
		t.Fatalf("unexpected principal: %+v", principal)
	}

	if err := service.ChangePassword(
		ctx,
		principal,
		"correct horse battery staple",
		"this is the replacement password",
		now.Add(2*time.Minute),
	); err != nil {
		t.Fatalf("ChangePassword: %v", err)
	}
	if _, err := service.ResolveSession(ctx, login.Credentials.Token, now.Add(3*time.Minute)); !errors.Is(err, store.ErrInvalidSession) {
		t.Fatalf("old session survived password change: %v", err)
	}
	if _, err := service.Login(ctx, "alice", "correct horse battery staple", now.Add(3*time.Minute)); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password remained valid: %v", err)
	}
	if _, err := service.Login(ctx, "alice", "this is the replacement password", now.Add(3*time.Minute)); err != nil {
		t.Fatalf("new password login: %v", err)
	}
}

func TestUnknownAndDisabledAccountsSharePublicError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 12, 0, 0, 0, time.UTC)
	dataStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "lan-chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = dataStore.Close() })
	service, err := NewService(dataStore, store.DefaultSessionPolicy())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	user, err := service.CreateUser(ctx, "disabled.user", "correct horse battery staple", now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := dataStore.SetUserDisabled(ctx, user.ID, true, now); err != nil {
		t.Fatalf("SetUserDisabled: %v", err)
	}

	for _, username := range []string{"missing.user", "disabled.user", "not valid!"} {
		if _, err := service.Login(ctx, username, "correct horse battery staple", now); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("username %q returned distinguishable error: %v", username, err)
		}
	}
}

func TestAdminCredentialsUpdatePreservesUserAndRequiresNewLogin(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 7, 29, 12, 0, 0, 0, time.UTC)
	dataStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "lan-chat.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = dataStore.Close() })
	service, err := NewService(dataStore, store.DefaultSessionPolicy())
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	const oldPassword = "the original account password"
	const newPassword = "the replacement account password"
	user, err := service.CreateUserForDepartment(ctx, "before.user", oldPassword, store.DepartmentBusiness, now)
	if err != nil {
		t.Fatalf("CreateUserForDepartment: %v", err)
	}
	login, err := service.Login(ctx, "before.user", oldPassword, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("initial login: %v", err)
	}
	newHash, err := auth.HashPassword(newPassword)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if err := dataStore.UpdateUserCredentials(
		ctx,
		user.ID,
		"after.user",
		newHash,
		now.Add(2*time.Minute),
	); err != nil {
		t.Fatalf("UpdateUserCredentials: %v", err)
	}

	if _, err := service.ResolveSession(ctx, login.Credentials.Token, now.Add(3*time.Minute)); !errors.Is(err, store.ErrInvalidSession) {
		t.Fatalf("old session survived credentials update: %v", err)
	}
	for _, attempt := range []struct {
		username string
		password string
	}{
		{username: "before.user", password: oldPassword},
		{username: "after.user", password: oldPassword},
	} {
		if _, err := service.Login(ctx, attempt.username, attempt.password, now.Add(3*time.Minute)); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("obsolete credentials still work for %q: %v", attempt.username, err)
		}
	}
	relogin, err := service.Login(ctx, "after.user", newPassword, now.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("new credentials login: %v", err)
	}
	if relogin.User.ID != user.ID || relogin.User.Department != store.DepartmentBusiness {
		t.Fatalf("user identity or department changed: %+v", relogin.User)
	}
}
