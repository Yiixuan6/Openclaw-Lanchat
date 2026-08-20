package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestDepartmentRoutingAndDepartmentChange(t *testing.T) {
	ctx := context.Background()
	dataStore, err := Open(ctx, filepath.Join(t.TempDir(), "departments.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer dataStore.Close()

	now := time.Now().UTC()
	user, err := dataStore.CreateUserForDepartment(ctx, "tech.user", testPasswordHash, DepartmentTechnology, now)
	if err != nil {
		t.Fatalf("create technology user: %v", err)
	}
	if user.Department != DepartmentTechnology {
		t.Fatalf("department=%q", user.Department)
	}

	conversation, err := dataStore.CreateConversation(ctx, user.ID, "技术工作", now)
	if err != nil {
		t.Fatalf("create conversation: %v", err)
	}
	record, err := dataStore.ConversationForUser(ctx, user.ID, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if record.AgentID != AgentTechnology {
		t.Fatalf("conversation agent=%q want %q", record.AgentID, AgentTechnology)
	}
	task, err := dataStore.CreateTask(ctx, user.ID, "技术任务", "完成技术分析", "", now)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if task.AgentID != AgentTechnology {
		t.Fatalf("task agent=%q want %q", task.AgentID, AgentTechnology)
	}

	credentials, _, err := dataStore.CreateSession(ctx, user.ID, DefaultSessionPolicy(), now)
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	principal, err := dataStore.ResolveSession(ctx, credentials.Token, DefaultSessionPolicy().IdleTTL, now)
	if err != nil {
		t.Fatalf("resolve session: %v", err)
	}
	if principal.Department != DepartmentTechnology {
		t.Fatalf("principal department=%q", principal.Department)
	}

	if err := dataStore.SetUserDepartment(ctx, user.ID, DepartmentBusiness, now.Add(time.Minute)); err != nil {
		t.Fatalf("change department: %v", err)
	}
	if _, err := dataStore.ResolveSession(ctx, credentials.Token, DefaultSessionPolicy().IdleTTL, now.Add(2*time.Minute)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("old session error=%v want invalid session", err)
	}
	unchanged, err := dataStore.ConversationForUser(ctx, user.ID, conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.AgentID != AgentTechnology {
		t.Fatalf("existing conversation agent changed to %q", unchanged.AgentID)
	}
	next, err := dataStore.CreateConversation(ctx, user.ID, "办公工作", now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	nextRecord, err := dataStore.ConversationForUser(ctx, user.ID, next.ID)
	if err != nil {
		t.Fatal(err)
	}
	if nextRecord.AgentID != AgentBusiness {
		t.Fatalf("new conversation agent=%q want %q", nextRecord.AgentID, AgentBusiness)
	}
}

func TestRejectsUnknownDepartment(t *testing.T) {
	if _, err := NormalizeDepartment("main"); !errors.Is(err, ErrInvalidDepartment) {
		t.Fatalf("NormalizeDepartment error=%v", err)
	}
}
