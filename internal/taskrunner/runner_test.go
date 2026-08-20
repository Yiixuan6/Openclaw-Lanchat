package taskrunner

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"lan-chat/internal/attachment"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

const passwordHash = "$argon2id$v=19$m=19456,t=2,p=1$MDEyMzQ1Njc4OWFiY2RlZg$MDEyMzQ1Njc4OWFiY2RlZjAxMjM0NTY3ODlhYmNkZWY"

type outputGateway struct{ instructions chan string }

func (gateway *outputGateway) Stream(ctx context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
	gateway.instructions <- request.Instructions
	line := ""
	for _, value := range strings.Split(request.Instructions, "\n") {
		if strings.HasPrefix(value, "Output directory: ") {
			line = strings.TrimPrefix(value, "Output directory: ")
		}
	}
	if line == "" {
		return os.ErrInvalid
	}
	if err := os.WriteFile(filepath.Join(line, "answer.txt"), []byte("background result"), 0o660); err != nil {
		return err
	}
	for _, event := range []openclaw.Event{{Kind: openclaw.EventCreated}, {Kind: openclaw.EventTextDelta, Text: "Task complete\n" + taskCompletionMarker}, {Kind: openclaw.EventCompleted}, {Kind: openclaw.EventDone}} {
		if err := handle(event); err != nil {
			return err
		}
	}
	return nil
}

type incompleteGateway struct {
	mu    sync.Mutex
	calls int
}

type eventualCompletionGateway struct {
	mu    sync.Mutex
	calls int
}

func (gateway *eventualCompletionGateway) Stream(_ context.Context, request openclaw.StreamRequest, handle openclaw.EventHandler) error {
	gateway.mu.Lock()
	gateway.calls++
	call := gateway.calls
	gateway.mu.Unlock()
	if call == 1 {
		return handle(openclaw.Event{Kind: openclaw.EventTextDelta, Text: "Delegated and waiting"})
	}
	if call == 2 {
		return handle(openclaw.Event{Kind: openclaw.EventTextDelta, Text: "No response from OpenClaw."})
	}
	outputDirectory := ""
	for _, line := range strings.Split(request.Instructions, "\n") {
		if strings.HasPrefix(line, "Output directory: ") {
			outputDirectory = strings.TrimPrefix(line, "Output directory: ")
		}
	}
	if outputDirectory == "" {
		return os.ErrInvalid
	}
	if err := os.WriteFile(filepath.Join(outputDirectory, "delegated.txt"), []byte("finished"), 0o660); err != nil {
		return err
	}
	return handle(openclaw.Event{Kind: openclaw.EventTextDelta, Text: "Delegated work finished\n" + taskCompletionMarker})
}

func (gateway *incompleteGateway) Stream(_ context.Context, _ openclaw.StreamRequest, handle openclaw.EventHandler) error {
	gateway.mu.Lock()
	gateway.calls++
	gateway.mu.Unlock()
	return handle(openclaw.Event{Kind: openclaw.EventTextDelta, Text: "Delegated and waiting"})
}

func TestRunnerCompletesQueuedTaskAndImportsOutput(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dataRoot, "lan-chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	user, err := s.CreateUser(ctx, "runner.user", passwordHash, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, user.ID, "Generate", "Create a text file", "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	files, err := attachment.NewManager(filepath.Join(dataRoot, "files"), attachment.Limits{MaxUploadBytes: 1024, MaxMessageUploadBytes: 3072, UserQuotaBytes: 1024 * 1024, ZipMaxExpandedBytes: 4096, ZipMaxEntries: 20, ZipMaxDepth: 1})
	if err != nil {
		t.Fatal(err)
	}
	inputContent := []byte("retained task input\n")
	saved, err := files.SaveTaskInput(ctx, user.ID, task.ID, "input.txt", bytes.NewReader(inputContent), 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddTaskInput(ctx, store.TaskInput{
		ID: saved.ID, UserID: user.ID, TaskID: task.ID, DisplayName: saved.DisplayName,
		Extension: saved.Extension, MediaType: saved.MediaType, SizeBytes: saved.SizeBytes,
		SHA256: saved.SHA256, RelativePath: saved.RelativePath, ProcessingMode: saved.ProcessingMode,
		CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.QueueTask(ctx, user.ID, task.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	gateway := &outputGateway{instructions: make(chan string, 1)}
	runner, err := New(Config{Store: s, Files: files, Gateway: gateway, ExchangeRoot: filepath.Join(dataRoot, "exchange"), TaskTimeout: time.Minute, TempRetention: time.Hour, UserQuotaBytes: 1024 * 1024, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Close(context.Background())
	runner.Wake()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, err := s.TaskForUser(ctx, user.ID, task.ID)
		if err == nil && current.Status == "completed" {
			if current.ResultText != "Task complete" {
				t.Fatalf("result=%q", current.ResultText)
			}
			outputs, err := s.ListTaskOutputs(ctx, user.ID, task.ID)
			if err != nil || len(outputs) != 1 || outputs[0].DisplayName != "answer.txt" {
				t.Fatalf("outputs=%+v err=%v", outputs, err)
			}
			instructions := <-gateway.instructions
			if !strings.Contains(instructions, "Do not read or write outside") || !strings.Contains(instructions, "Output directory:") {
				t.Fatalf("unsafe instructions: %s", instructions)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("task did not complete")
}

func TestRunnerWaitsForEventuallyCompletedDelegation(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dataRoot, "lan-chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	user, _ := s.CreateUser(ctx, "eventual.user", passwordHash, time.Now())
	task, _ := s.CreateTask(ctx, user.ID, "Delegate", "Delegate this work", "", time.Now())
	_, _ = s.QueueTask(ctx, user.ID, task.ID, time.Now())
	files, _ := attachment.NewManager(filepath.Join(dataRoot, "files"), attachment.Limits{MaxUploadBytes: 1024, MaxMessageUploadBytes: 3072, UserQuotaBytes: 1024 * 1024, ZipMaxExpandedBytes: 4096, ZipMaxEntries: 20, ZipMaxDepth: 1})
	gateway := &eventualCompletionGateway{}
	runner, err := New(Config{Store: s, Files: files, Gateway: gateway, ExchangeRoot: filepath.Join(dataRoot, "exchange"), TaskTimeout: time.Minute, TempRetention: time.Hour, UserQuotaBytes: 1024 * 1024, CompletionPollInterval: time.Millisecond, CompletionPollLimit: 3, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Close(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, err := s.TaskForUser(ctx, user.ID, task.ID)
		if err == nil && current.Status == "completed" {
			if current.ResultText != "Delegated work finished" {
				t.Fatalf("result=%q", current.ResultText)
			}
			outputs, err := s.ListTaskOutputs(ctx, user.ID, task.ID)
			if err != nil || len(outputs) != 1 || outputs[0].DisplayName != "delegated.txt" {
				t.Fatalf("outputs=%+v err=%v", outputs, err)
			}
			gateway.mu.Lock()
			calls := gateway.calls
			gateway.mu.Unlock()
			if calls != 3 {
				t.Fatalf("calls=%d want 3", calls)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("delegated task did not complete")
}

func TestRunnerRejectsIncompleteDelegationAndRetainsExchange(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	s, err := store.Open(ctx, filepath.Join(dataRoot, "lan-chat.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	user, _ := s.CreateUser(ctx, "incomplete.user", passwordHash, time.Now())
	task, _ := s.CreateTask(ctx, user.ID, "Delegate", "Delegate this work", "", time.Now())
	_, _ = s.QueueTask(ctx, user.ID, task.ID, time.Now())
	files, _ := attachment.NewManager(filepath.Join(dataRoot, "files"), attachment.Limits{MaxUploadBytes: 1024, MaxMessageUploadBytes: 3072, UserQuotaBytes: 1024 * 1024, ZipMaxExpandedBytes: 4096, ZipMaxEntries: 20, ZipMaxDepth: 1})
	gateway := &incompleteGateway{}
	exchangeRoot := filepath.Join(dataRoot, "exchange")
	runner, err := New(Config{Store: s, Files: files, Gateway: gateway, ExchangeRoot: exchangeRoot, TaskTimeout: time.Minute, TempRetention: time.Hour, UserQuotaBytes: 1024 * 1024, CompletionPollInterval: time.Millisecond, CompletionPollLimit: 2, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer runner.Close(context.Background())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		current, err := s.TaskForUser(ctx, user.ID, task.ID)
		if err == nil && current.Status == "failed" {
			if current.ErrorCode != "task_incomplete" {
				t.Fatalf("task=%+v", current)
			}
			gateway.mu.Lock()
			calls := gateway.calls
			gateway.mu.Unlock()
			if calls != 3 {
				t.Fatalf("calls=%d want 3", calls)
			}
			if _, err := os.Stat(filepath.Join(exchangeRoot, "task_"+task.ID)); err != nil {
				t.Fatalf("retained exchange missing: %v", err)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("incomplete task did not fail")
}
