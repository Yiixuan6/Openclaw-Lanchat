package store

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConversationAndMappingSurviveRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "restart.sqlite")
	now := time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
	first, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	user, err := first.CreateUser(ctx, "restart.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	conversation, err := first.CreateConversation(ctx, user.ID, "Restart", now)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	_, assistant, recordBefore, err := first.CreateTurn(ctx, user.ID, conversation.ID, "persist me", now)
	if err != nil {
		t.Fatalf("CreateTurn: %v", err)
	}
	if err := first.FinishAssistantMessage(ctx, user.ID, conversation.ID, assistant.ID, "persisted", "resp_restart", "completed", now); err != nil {
		t.Fatalf("FinishAssistantMessage: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}

	second, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer second.Close()
	recordAfter, err := second.ConversationForUser(ctx, user.ID, conversation.ID)
	if err != nil {
		t.Fatalf("ConversationForUser after restart: %v", err)
	}
	if recordAfter.OpenClawSessionKey != recordBefore.OpenClawSessionKey {
		t.Fatal("OpenClaw session mapping changed across restart")
	}
	messages, err := second.ListMessages(ctx, user.ID, conversation.ID)
	if err != nil || len(messages) != 2 || messages[1].Content != "persisted" {
		t.Fatalf("history did not survive restart: messages=%+v err=%v", messages, err)
	}
}

func TestInterruptedAssistantMessageIsRecoveredAsFailed(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
	user, err := dataStore.CreateUser(ctx, "recovery.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "Recovery", now)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	_, _, _, err = dataStore.CreateTurn(ctx, user.ID, conversation.ID, "interrupted", now)
	if err != nil {
		t.Fatalf("CreateTurn: %v", err)
	}
	recovered, err := dataStore.RecoverInterruptedMessages(ctx)
	if err != nil || recovered != 1 {
		t.Fatalf("RecoverInterruptedMessages count=%d err=%v", recovered, err)
	}
	messages, err := dataStore.ListMessages(ctx, user.ID, conversation.ID)
	if err != nil || len(messages) != 2 || messages[1].Status != "failed" {
		t.Fatalf("interrupted message not recovered: %+v err=%v", messages, err)
	}
}

func TestConversationOwnershipIsEnforcedByEveryOperation(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
	alice, err := dataStore.CreateUser(ctx, "alice.owner", testPasswordHash, now)
	if err != nil {
		t.Fatalf("create alice: %v", err)
	}
	bob, err := dataStore.CreateUser(ctx, "bob.outsider", testPasswordHash, now)
	if err != nil {
		t.Fatalf("create bob: %v", err)
	}
	conversation, err := dataStore.CreateConversation(ctx, alice.ID, "Alice private", now)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	record, err := dataStore.ConversationForUser(ctx, alice.ID, conversation.ID)
	if err != nil {
		t.Fatalf("ConversationForUser: %v", err)
	}
	if !strings.HasPrefix(record.OpenClawSessionKey, "lan-chat:"+alice.ID+":") {
		t.Fatalf("unexpected session namespace: %q", record.OpenClawSessionKey)
	}

	assertNotFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, ErrConversationNotFound) {
			t.Fatalf("%s should hide cross-user resource, got %v", name, err)
		}
	}
	_, err = dataStore.ConversationForUser(ctx, bob.ID, conversation.ID)
	assertNotFound("read", err)
	_, err = dataStore.RenameConversation(ctx, bob.ID, conversation.ID, "stolen", now)
	assertNotFound("rename", err)
	_, _, _, err = dataStore.CreateTurn(ctx, bob.ID, conversation.ID, "read this", now)
	assertNotFound("send", err)
	_, err = dataStore.ListMessages(ctx, bob.ID, conversation.ID)
	assertNotFound("history", err)
	assertNotFound("delete", dataStore.DeleteConversation(ctx, bob.ID, conversation.ID))

	if _, err := dataStore.ConversationForUser(ctx, alice.ID, conversation.ID); err != nil {
		t.Fatalf("cross-user attempts changed owner resource: %v", err)
	}
}

func TestConversationHistoryPersistsAndHidesGatewaySessionKey(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
	user, err := dataStore.CreateUser(ctx, "history.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "Persistent history", now)
	if err != nil {
		t.Fatalf("CreateConversation: %v", err)
	}
	userMessage, assistantMessage, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "Hello assistant", now.Add(time.Second))
	if err != nil {
		t.Fatalf("CreateTurn: %v", err)
	}
	if err := dataStore.FinishAssistantMessage(ctx, user.ID, conversation.ID, assistantMessage.ID, "Hello user", "resp_secret", "completed", now.Add(2*time.Second)); err != nil {
		t.Fatalf("FinishAssistantMessage: %v", err)
	}
	messages, err := dataStore.ListMessages(ctx, user.ID, conversation.ID)
	if err != nil {
		t.Fatalf("ListMessages: %v", err)
	}
	if len(messages) != 2 || messages[0].ID != userMessage.ID || messages[1].Content != "Hello user" || messages[1].Status != "completed" {
		t.Fatalf("unexpected history: %+v", messages)
	}
	if messages[1].OpenClawResponseID != "resp_secret" {
		t.Fatal("server-side response id did not persist")
	}
	if strings.Contains(conversation.Title, "lan-chat:") {
		t.Fatal("public conversation exposed its Gateway session key")
	}
}

func TestCompletedHistoryBeforeRecoversAcrossFailedAssistantTurn(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 8, 5, 9, 0, 0, 0, time.UTC)
	user, err := dataStore.CreateUser(ctx, "replay.user", testPasswordHash, now)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := dataStore.CreateConversation(ctx, user.ID, "Replay", now)
	if err != nil {
		t.Fatal(err)
	}
	_, firstAssistant, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "第一问", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := dataStore.FinishAssistantMessage(ctx, user.ID, conversation.ID, firstAssistant.ID, "第一答", "resp_first", "completed", now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	_, failedAssistant, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "失败前的第二问", now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if err := dataStore.FinishAssistantMessage(ctx, user.ID, conversation.ID, failedAssistant.ID, "partial", "resp_failed", "failed", now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	thirdUser, _, _, err := dataStore.CreateTurn(ctx, user.ID, conversation.ID, "请继续", now.Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}

	history, err := dataStore.CompletedHistoryBefore(ctx, user.ID, conversation.ID, thirdUser.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Fatalf("history=%+v", history)
	}
	want := []struct{ role, content string }{{"user", "第一问"}, {"assistant", "第一答"}, {"user", "失败前的第二问"}}
	for index, expected := range want {
		if history[index].Role != expected.role || history[index].Content != expected.content {
			t.Fatalf("history[%d]=%+v want role=%s content=%s", index, history[index], expected.role, expected.content)
		}
	}
}

func TestAuditContainsMetadataWithoutMessageContent(t *testing.T) {
	dataStore := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 20, 14, 0, 0, 0, time.UTC)
	user, err := dataStore.CreateUser(ctx, "audit.user", testPasswordHash, now)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	err = dataStore.AppendAudit(ctx, AuditEvent{
		OccurredAt:  now,
		ActorUserID: user.ID,
		EventType:   "message.send",
		Outcome:     "success",
		ClientIP:    "192.0.2.21",
		ResourceID:  "cnv_test",
	})
	if err != nil {
		t.Fatalf("AppendAudit: %v", err)
	}
	events, err := dataStore.RecentAudit(ctx, 10)
	if err != nil {
		t.Fatalf("RecentAudit: %v", err)
	}
	if len(events) != 1 || events[0].ActorUserID != user.ID || events[0].Details != "" {
		t.Fatalf("unexpected audit event: %+v", events)
	}
}
