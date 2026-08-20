package admincli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lan-chat/internal/store"
)

const adminCLITestPasswordHash = "$argon2id$v=19$m=19456,t=2,p=1$MDEyMzQ1Njc4OWFiY2RlZg$MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"

func TestUserListShowsDepartmentAndStateWithoutCredentialData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "lan-chat.sqlite")
	dataStore, err := store.Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Date(2026, 7, 29, 13, 0, 0, 0, time.UTC)
	technologyUser, err := dataStore.CreateUserForDepartment(
		ctx,
		"tech.user",
		adminCLITestPasswordHash,
		store.DepartmentTechnology,
		now,
	)
	if err != nil {
		t.Fatalf("create technology user: %v", err)
	}
	businessUser, err := dataStore.CreateUserForDepartment(
		ctx,
		"office.user",
		adminCLITestPasswordHash,
		store.DepartmentBusiness,
		now.Add(time.Second),
	)
	if err != nil {
		t.Fatalf("create business user: %v", err)
	}
	if err := dataStore.SetUserDisabled(ctx, businessUser.ID, true, now.Add(2*time.Second)); err != nil {
		t.Fatalf("disable business user: %v", err)
	}
	if err := dataStore.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	if err := Run(
		[]string{"user", "list", "--db", path},
		&stdout,
		&stderr,
	); err != nil {
		t.Fatalf("Run user list: %v; stderr=%s", err, stderr.String())
	}
	output := stdout.String()
	for _, expected := range []string{
		"账号",
		"部门",
		"状态",
		"tech.user",
		"技术部门",
		"正常",
		"office.user",
		"办公部门",
		"停用",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("output missing %q:\n%s", expected, output)
		}
	}
	for _, forbidden := range []string{
		adminCLITestPasswordHash,
		technologyUser.ID,
		businessUser.ID,
	} {
		if strings.Contains(output, forbidden) {
			t.Errorf("output exposed internal credential data %q:\n%s", forbidden, output)
		}
	}
}

func TestUserUpdateRequiresBothAccountNamesBeforeOpeningDatabase(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	err := Run(
		[]string{"user", "update", "--db", "missing.sqlite", "--username", "old.user"},
		&stdout,
		&stderr,
	)
	if err == nil || !strings.Contains(err.Error(), "--new-username") {
		t.Fatalf("expected missing --new-username error, got %v", err)
	}
}

func TestUserDeleteRequiresMatchingConfirmationAndRemovesExactUserFiles(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	databasePath := filepath.Join(root, "lan-chat.sqlite")
	storageRoot := filepath.Join(root, "files")
	dataStore, err := store.Open(ctx, databasePath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	now := time.Date(2026, 7, 30, 10, 0, 0, 0, time.UTC)
	target, err := dataStore.CreateUserForDepartment(
		ctx,
		"delete.user",
		adminCLITestPasswordHash,
		store.DepartmentBusiness,
		now,
	)
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	other, err := dataStore.CreateUserForDepartment(
		ctx,
		"keep.user",
		adminCLITestPasswordHash,
		store.DepartmentMarket,
		now.Add(time.Second),
	)
	if err != nil {
		t.Fatalf("create other user: %v", err)
	}
	if err := dataStore.Close(); err != nil {
		t.Fatalf("close setup store: %v", err)
	}

	targetFile := filepath.Join(storageRoot, "users", target.ID, "tasks", "tsk_target", "outputs", "out_target", "result.txt")
	otherFile := filepath.Join(storageRoot, "users", other.ID, "tasks", "tsk_other", "outputs", "out_other", "keep.txt")
	for _, filename := range []string{targetFile, otherFile} {
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			t.Fatalf("create user tree: %v", err)
		}
		if err := os.WriteFile(filename, []byte("test"), 0o600); err != nil {
			t.Fatalf("write user file: %v", err)
		}
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	err = Run(
		[]string{
			"user", "delete",
			"--db", databasePath,
			"--storage-root", storageRoot,
			"--username", "delete.user",
			"--confirm-username", "keep.user",
		},
		&stdout,
		&stderr,
	)
	if err == nil || !strings.Contains(err.Error(), "确认账号") {
		t.Fatalf("mismatched confirmation was accepted: %v", err)
	}
	checkStore, err := store.Open(ctx, databasePath)
	if err != nil {
		t.Fatalf("reopen after rejected delete: %v", err)
	}
	if _, err := checkStore.UserCredentialsByUsername(ctx, "delete.user"); err != nil {
		t.Fatalf("rejected delete changed target user: %v", err)
	}
	if err := checkStore.Close(); err != nil {
		t.Fatalf("close rejected-delete store: %v", err)
	}
	if _, err := os.Stat(targetFile); err != nil {
		t.Fatalf("rejected delete changed target files: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	if err := Run(
		[]string{
			"user", "delete",
			"--db", databasePath,
			"--storage-root", storageRoot,
			"--username", "delete.user",
			"--confirm-username", "delete.user",
		},
		&stdout,
		&stderr,
	); err != nil {
		t.Fatalf("Run user delete: %v; stderr=%s", err, stderr.String())
	}
	if !strings.Contains(stdout.String(), "用户已永久删除") {
		t.Fatalf("missing delete confirmation: %s", stdout.String())
	}

	checkStore, err = store.Open(ctx, databasePath)
	if err != nil {
		t.Fatalf("reopen after delete: %v", err)
	}
	defer checkStore.Close()
	if _, err := checkStore.UserCredentialsByUsername(ctx, "delete.user"); !errors.Is(err, store.ErrUserNotFound) {
		t.Fatalf("target user still exists: %v", err)
	}
	if _, err := checkStore.UserCredentialsByUsername(ctx, "keep.user"); err != nil {
		t.Fatalf("other user changed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(storageRoot, "users", target.ID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target user tree still exists: %v", err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("other user file changed: %v", err)
	}
}

func TestUserDeleteRequiresConfirmationBeforeOpeningDatabase(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	err := Run(
		[]string{"user", "delete", "--db", "missing.sqlite", "--username", "delete.user"},
		&stdout,
		&stderr,
	)
	if err == nil || !strings.Contains(err.Error(), "--confirm-username") {
		t.Fatalf("expected missing --confirm-username error, got %v", err)
	}
}
