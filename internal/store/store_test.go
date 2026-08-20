package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testPasswordHash = "$argon2id$v=19$m=19456,t=2,p=1$MDEyMzQ1Njc4OWFiY2RlZg$MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"

func openTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "lan-chat.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return store
}

func TestUserNormalizationAndUniqueness(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC)

	user, err := store.CreateUser(ctx, "  Alice.Admin ", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if user.Username != "alice.admin" {
		t.Fatalf("unexpected normalized username: %q", user.Username)
	}
	if _, err := store.CreateUser(ctx, "ALICE.ADMIN", testPasswordHash, now); !errors.Is(err, ErrUserExists) {
		t.Fatalf("expected ErrUserExists, got %v", err)
	}

	credentials, err := store.UserCredentialsByUsername(ctx, "Alice.Admin")
	if err != nil {
		t.Fatalf("UserCredentialsByUsername: %v", err)
	}
	if credentials.ID != user.ID || credentials.PasswordHash != testPasswordHash {
		t.Fatal("stored credentials did not round trip")
	}
}

func TestUpdateUserCredentialsPreservesIdentityAndOwnedData(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 29, 9, 0, 0, 0, time.UTC)
	policy := SessionPolicy{IdleTTL: 30 * time.Minute, AbsoluteTTL: 2 * time.Hour}

	user, err := dataStore.CreateUserForDepartment(
		ctx,
		"original.user",
		testPasswordHash,
		DepartmentTechnology,
		now,
	)
	if err != nil {
		t.Fatalf("CreateUserForDepartment: %v", err)
	}
	sessionCredentials, _, err := dataStore.CreateSession(ctx, user.ID, policy, now)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "保留的对话", now)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	task, err := dataStore.CreateTask(ctx, user.ID, "保留的任务", "继续处理资料", "", now)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	replacementHash := testPasswordHash + "-replacement"
	if err := dataStore.UpdateUserCredentials(
		ctx,
		user.ID,
		"renamed.user",
		replacementHash,
		now.Add(time.Minute),
	); err != nil {
		t.Fatalf("UpdateUserCredentials: %v", err)
	}

	if _, err := dataStore.UserCredentialsByUsername(ctx, "original.user"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("old username still resolves: %v", err)
	}
	updated, err := dataStore.UserCredentialsByUsername(ctx, "renamed.user")
	if err != nil {
		t.Fatalf("lookup renamed user: %v", err)
	}
	if updated.ID != user.ID {
		t.Fatalf("user identity changed: got %q want %q", updated.ID, user.ID)
	}
	if updated.Department != DepartmentTechnology {
		t.Fatalf("department changed: %q", updated.Department)
	}
	if updated.PasswordHash != replacementHash || updated.AuthVersion != user.AuthVersion+1 {
		t.Fatalf("credentials were not updated as one revision: %+v", updated)
	}
	if _, err := dataStore.ResolveSession(ctx, sessionCredentials.Token, policy.IdleTTL, now.Add(2*time.Minute)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("old session survived credentials update: %v", err)
	}

	conversations, err := dataStore.ListConversations(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListConversations: %v", err)
	}
	if len(conversations) != 1 || conversations[0].ID != conversation.ID {
		t.Fatalf("conversation ownership changed: %+v", conversations)
	}
	tasks, err := dataStore.ListTasks(ctx, user.ID)
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != task.ID {
		t.Fatalf("task ownership changed: %+v", tasks)
	}
}

func TestUpdateUserCredentialsConflictRollsBack(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 29, 10, 0, 0, 0, time.UTC)
	policy := SessionPolicy{IdleTTL: 30 * time.Minute, AbsoluteTTL: 2 * time.Hour}

	alice, err := dataStore.CreateUser(ctx, "alice.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	if _, err := dataStore.CreateUser(ctx, "bob.user", testPasswordHash, now); err != nil {
		t.Fatalf("create bob: %v", err)
	}
	sessionCredentials, _, err := dataStore.CreateSession(ctx, alice.ID, policy, now)
	if err != nil {
		t.Fatalf("create alice session: %v", err)
	}

	if err := dataStore.UpdateUserCredentials(
		ctx,
		alice.ID,
		"bob.user",
		testPasswordHash+"-replacement",
		now.Add(time.Minute),
	); !errors.Is(err, ErrUserExists) {
		t.Fatalf("expected ErrUserExists, got %v", err)
	}
	unchanged, err := dataStore.UserCredentialsByUsername(ctx, "alice.user")
	if err != nil {
		t.Fatalf("alice disappeared after rollback: %v", err)
	}
	if unchanged.PasswordHash != testPasswordHash || unchanged.AuthVersion != alice.AuthVersion {
		t.Fatalf("alice credentials changed after rollback: %+v", unchanged)
	}
	if _, err := dataStore.ResolveSession(ctx, sessionCredentials.Token, policy.IdleTTL, now.Add(2*time.Minute)); err != nil {
		t.Fatalf("alice session was revoked by rolled-back update: %v", err)
	}
}

func TestListUsersIncludesDepartmentAndState(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 29, 11, 0, 0, 0, time.UTC)

	first, err := dataStore.CreateUserForDepartment(ctx, "tech.user", testPasswordHash, DepartmentTechnology, now)
	if err != nil {
		t.Fatalf("create technology user: %v", err)
	}
	second, err := dataStore.CreateUserForDepartment(ctx, "office.user", testPasswordHash, DepartmentBusiness, now.Add(time.Second))
	if err != nil {
		t.Fatalf("create business user: %v", err)
	}
	if err := dataStore.SetUserDisabled(ctx, second.ID, true, now.Add(2*time.Second)); err != nil {
		t.Fatalf("disable business user: %v", err)
	}

	users, err := dataStore.ListUsers(ctx)
	if err != nil {
		t.Fatalf("ListUsers: %v", err)
	}
	if len(users) != 2 {
		t.Fatalf("user count=%d want 2", len(users))
	}
	if users[0].ID != first.ID || users[0].Department != DepartmentTechnology || users[0].Disabled {
		t.Fatalf("unexpected first user: %+v", users[0])
	}
	if users[1].ID != second.ID || users[1].Department != DepartmentBusiness || !users[1].Disabled {
		t.Fatalf("unexpected second user: %+v", users[1])
	}
}

func TestNicknameUpdatePreservesSessionAndStableUserID(t *testing.T) {
	ctx := context.Background()
	dataStore := openTestStore(t)
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	user, err := dataStore.CreateUserForDepartmentWithNickname(
		ctx, "nickname.user", "初始昵称", testPasswordHash, DepartmentBusiness, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	policy := DefaultSessionPolicy()
	session, _, err := dataStore.CreateSession(ctx, user.ID, policy, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := dataStore.SetUserNickname(ctx, user.ID, "新昵称", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	principal, err := dataStore.ResolveSession(ctx, session.Token, policy.IdleTTL, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("nickname update revoked session: %v", err)
	}
	if principal.UserID != user.ID || principal.Username != user.Username || principal.Nickname != "新昵称" {
		t.Fatalf("unexpected principal after nickname update: %+v", principal)
	}
}

func TestDeleteUserCascadesOwnedDatabaseRecords(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 30, 9, 0, 0, 0, time.UTC)
	policy := SessionPolicy{IdleTTL: 30 * time.Minute, AbsoluteTTL: 2 * time.Hour}

	user, err := dataStore.CreateUserForDepartment(
		ctx,
		"delete.user",
		testPasswordHash,
		DepartmentBusiness,
		now,
	)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, _, err := dataStore.CreateSession(ctx, user.ID, policy, now); err != nil {
		t.Fatalf("create session: %v", err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "待删除对话", now)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	if _, _, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "待删除消息", now); err != nil {
		t.Fatalf("create turn: %v", err)
	}
	if _, err := dataStore.CreateAttachment(ctx, Attachment{
		ID: "att_delete", UserID: user.ID, ConversationID: conversation.ID,
		DisplayName: "delete.pdf", Extension: ".pdf", MediaType: "application/pdf",
		SizeBytes: 10, SHA256: strings.Repeat("a", 64),
		RelativePath:   "users/" + user.ID + "/conversations/" + conversation.ID + "/uploads/att_delete/att_delete.pdf",
		ProcessingMode: "direct", CreatedAt: now,
	}); err != nil {
		t.Fatalf("create attachment: %v", err)
	}
	task, err := dataStore.CreateTask(ctx, user.ID, "待删除任务", "处理资料", "", now)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if _, err := dataStore.AddTaskInput(ctx, TaskInput{
		ID: "input_delete", UserID: user.ID, TaskID: task.ID,
		DisplayName: "input.pdf", Extension: ".pdf", MediaType: "application/pdf",
		SizeBytes: 10, SHA256: strings.Repeat("b", 64),
		RelativePath:   "users/" + user.ID + "/tasks/" + task.ID + "/inputs/input_delete/input_delete.pdf",
		ProcessingMode: "direct", CreatedAt: now,
	}); err != nil {
		t.Fatalf("create task input: %v", err)
	}
	if err := dataStore.AppendAudit(ctx, AuditEvent{
		OccurredAt: now, ActorUserID: user.ID, EventType: "test.user.activity",
		Outcome: "success", ResourceID: user.ID,
	}); err != nil {
		t.Fatalf("append audit: %v", err)
	}

	if err := dataStore.DeleteUser(ctx, user.ID); err != nil {
		t.Fatalf("DeleteUser: %v", err)
	}
	if _, err := dataStore.UserCredentialsByUsername(ctx, "delete.user"); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("deleted username still resolves: %v", err)
	}
	for _, table := range []string{
		"sessions",
		"conversations",
		"messages",
		"attachments",
		"tasks",
		"task_inputs",
	} {
		var count int
		if err := dataStore.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM "+table).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Errorf("%s retained %d rows after user deletion", table, count)
		}
	}
	var actorUserID *string
	if err := dataStore.db.QueryRowContext(
		ctx,
		"SELECT actor_user_id FROM audit_events WHERE event_type = 'test.user.activity'",
	).Scan(&actorUserID); err != nil {
		t.Fatalf("read retained audit event: %v", err)
	}
	if actorUserID != nil {
		t.Fatalf("audit actor was not detached from deleted user: %q", *actorUserID)
	}
	if err := dataStore.DeleteUser(ctx, user.ID); !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("second deletion should report ErrUserNotFound, got %v", err)
	}
}

func TestSessionIsolationExpiryAndRevocation(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC)
	policy := SessionPolicy{IdleTTL: 30 * time.Minute, AbsoluteTTL: 2 * time.Hour}

	alice, err := store.CreateUser(ctx, "alice", testPasswordHash, now)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := store.CreateUser(ctx, "bob.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	aliceCredentials, _, err := store.CreateSession(ctx, alice.ID, policy, now)
	if err != nil {
		t.Fatalf("create alice session: %v", err)
	}
	bobCredentials, _, err := store.CreateSession(ctx, bob.ID, policy, now)
	if err != nil {
		t.Fatalf("create bob session: %v", err)
	}
	if aliceCredentials.Token == bobCredentials.Token {
		t.Fatal("different users received the same token")
	}

	principal, err := store.ResolveSession(ctx, aliceCredentials.Token, policy.IdleTTL, now.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("resolve alice session: %v", err)
	}
	if principal.UserID != alice.ID || principal.Username != "alice" {
		t.Fatalf("alice session crossed identity boundary: %+v", principal)
	}
	principal, err = store.ResolveSession(ctx, bobCredentials.Token, policy.IdleTTL, now.Add(10*time.Minute))
	if err != nil {
		t.Fatalf("resolve bob session: %v", err)
	}
	if principal.UserID != bob.ID || principal.Username != "bob.user" {
		t.Fatalf("bob session crossed identity boundary: %+v", principal)
	}

	if _, err := store.ResolveSession(ctx, aliceCredentials.Token, policy.IdleTTL, now.Add(41*time.Minute)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected idle expiry, got %v", err)
	}
	if err := store.SetUserDisabled(ctx, bob.ID, true, now.Add(time.Hour)); err != nil {
		t.Fatalf("disable bob: %v", err)
	}
	if _, err := store.ResolveSession(ctx, bobCredentials.Token, policy.IdleTTL, now.Add(time.Hour)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected revoked bob session, got %v", err)
	}
}

func TestSessionStoresOnlyDigestAndHonorsAbsoluteExpiry(t *testing.T) {
	store := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 10, 0, 0, 0, time.UTC)
	policy := SessionPolicy{IdleTTL: time.Hour, AbsoluteTTL: 2 * time.Hour}
	user, err := store.CreateUser(ctx, "charlie", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	credentials, _, err := store.CreateSession(ctx, user.ID, policy, now)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	var storedLength int
	if err := store.db.QueryRowContext(ctx, "SELECT length(token_hash) FROM sessions").Scan(&storedLength); err != nil {
		t.Fatalf("read token digest: %v", err)
	}
	if storedLength != 32 || len(credentials.Token) == 32 {
		t.Fatalf("unexpected token storage lengths: digest=%d token=%d", storedLength, len(credentials.Token))
	}
	if err := store.ValidateCSRF(ctx, credentials.Token, credentials.CSRFToken); err != nil {
		t.Fatalf("ValidateCSRF: %v", err)
	}
	if err := store.ValidateCSRF(ctx, credentials.Token, credentials.Token); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected CSRF mismatch, got %v", err)
	}

	if _, err := store.ResolveSession(ctx, credentials.Token, policy.IdleTTL, now.Add(20*time.Minute)); err != nil {
		t.Fatalf("first refresh before idle expiry: %v", err)
	}
	if _, err := store.ResolveSession(ctx, credentials.Token, policy.IdleTTL, now.Add(70*time.Minute)); err != nil {
		t.Fatalf("second refresh before absolute expiry: %v", err)
	}
	if _, err := store.ResolveSession(ctx, credentials.Token, policy.IdleTTL, now.Add(2*time.Hour)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("expected absolute expiry, got %v", err)
	}
}

func TestSchemaVersionPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lan-chat.db")
	ctx := context.Background()
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	second, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer second.Close()
	var version int
	if err := second.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		t.Fatalf("read version: %v", err)
	}
	if version != schemaVersion {
		t.Fatalf("schema version=%d want %d", version, schemaVersion)
	}
}
