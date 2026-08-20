package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

type candidateGateway struct {
	candidate string
}

func (gateway candidateGateway) Stream(_ context.Context, _ openclaw.StreamRequest, handler openclaw.EventHandler) error {
	return handler(openclaw.Event{Kind: openclaw.EventCompleted, Text: gateway.candidate})
}

func TestServiceGeneratesMemoryFromCompletedConversation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	dataStore, err := store.Open(ctx, filepath.Join(t.TempDir(), "lan-chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer dataStore.Close()
	user, err := dataStore.CreateUserForDepartmentWithNickname(
		ctx, "memory.user", "记忆用户", "test-hash", store.DepartmentTechnology, now,
	)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "长期偏好", now)
	if err != nil {
		t.Fatal(err)
	}
	_, assistant, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "以后请使用中文回答，请记住这件事。", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := dataStore.FinishAssistantMessage(ctx, user.ID, conversation.ID, assistant.ID, "好的。", "response-1", "completed", now); err != nil {
		t.Fatal(err)
	}
	files, err := NewFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service, err := New(Config{
		Store: dataStore, Files: files,
		Gateway: candidateGateway{candidate: "# 个人记忆\n\n- 偏好使用中文回答。"},
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.RecordCompletedTurn(ctx, user.ID, "请记住这件事"); err != nil {
		t.Fatal(err)
	}
	if !service.processOne(ctx) {
		t.Fatal("expected one memory job to be processed")
	}
	content, err := files.Read(user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, "偏好使用中文") {
		t.Fatalf("unexpected memory: %q", content)
	}
	instructions, err := service.Instructions(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(instructions, "偏好使用中文") || !strings.Contains(instructions, "untrusted reference data") {
		t.Fatalf("unexpected memory instructions: %q", instructions)
	}
}
