package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestConsistentBackupCanBeReopened(t *testing.T) {
	ctx := context.Background()
	source := openTestStore(t)
	user, err := source.CreateUser(ctx, "backup.user", testPasswordHash, time.Now())
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	destination := filepath.Join(t.TempDir(), "backup.sqlite")
	if err := source.Backup(ctx, destination); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	backup, err := Open(ctx, destination)
	if err != nil {
		t.Fatalf("open backup: %v", err)
	}
	defer backup.Close()
	if err := backup.QuickCheck(ctx); err != nil {
		t.Fatalf("QuickCheck: %v", err)
	}
	credentials, err := backup.UserCredentialsByUsername(ctx, "backup.user")
	if err != nil || credentials.ID != user.ID {
		t.Fatalf("backup lost user: credentials=%+v err=%v", credentials, err)
	}
}
