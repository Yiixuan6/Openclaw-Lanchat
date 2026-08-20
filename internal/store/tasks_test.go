package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTaskLifecycleIsolationAndFiles(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Date(2026, 7, 21, 10, 0, 0, 0, time.UTC)
	alice, err := s.CreateUser(ctx, "task.alice", testPasswordHash, now)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := s.CreateUser(ctx, "task.bob", testPasswordHash, now)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask(ctx, alice.ID, "Build report", "Create one text report", "", now)
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != "draft" || !strings.HasPrefix(task.SessionKey, "lan-chat:"+alice.ID+":task:") {
		t.Fatalf("unexpected task: %+v", task)
	}
	if _, err := s.TaskForUser(ctx, bob.ID, task.ID); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("cross-user read=%v", err)
	}

	const inputSize = int64(10 * 1024 * 1024)
	for index := 0; index < 5; index++ {
		id := fmt.Sprintf("att_input_%d", index)
		_, err := s.AddTaskInput(ctx, TaskInput{ID: id, UserID: alice.ID, TaskID: task.ID, DisplayName: "input.pdf",
			Extension: ".pdf", MediaType: "application/pdf", SizeBytes: inputSize, SHA256: strings.Repeat("a", 64),
			RelativePath: "users/" + alice.ID + "/tasks/" + task.ID + "/inputs/" + id + "/" + id + ".pdf", ProcessingMode: "direct", CreatedAt: now})
		if err != nil {
			t.Fatalf("add input %d: %v", index, err)
		}
	}
	fillSize := MaxTaskInputBytes - 5*inputSize
	if _, err := s.AddTaskInput(ctx, TaskInput{ID: "att_fill", UserID: alice.ID, TaskID: task.ID, DisplayName: "fill.pdf", Extension: ".pdf", MediaType: "application/pdf", SizeBytes: fillSize, SHA256: strings.Repeat("b", 64), RelativePath: "fill", ProcessingMode: "direct", CreatedAt: now}); err != nil {
		t.Fatalf("exact 100 MiB input total: %v", err)
	}
	if _, err := s.AddTaskInput(ctx, TaskInput{ID: "att_extra", UserID: alice.ID, TaskID: task.ID, DisplayName: "extra.pdf", Extension: ".pdf", MediaType: "application/pdf", SizeBytes: 1, SHA256: strings.Repeat("b", 64), RelativePath: "extra", ProcessingMode: "direct", CreatedAt: now}); !errors.Is(err, ErrTaskInputLimit) {
		t.Fatalf("input limit=%v", err)
	}

	if _, err := s.QueueTask(ctx, alice.ID, task.ID, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.ClaimNextTask(ctx, now.Add(2*time.Minute))
	if err != nil || claimed.ID != task.ID || claimed.Status != "running" {
		t.Fatalf("claim=%+v err=%v", claimed, err)
	}
	if _, err := s.ClaimNextTask(ctx, now); !errors.Is(err, ErrTaskNotFound) {
		t.Fatalf("second claim=%v", err)
	}
	output, err := s.AddTaskOutput(ctx, TaskOutput{ID: "out_test", UserID: alice.ID, TaskID: task.ID, DisplayName: "report.txt", Extension: ".txt", MediaType: "text/plain", SizeBytes: 20, SHA256: strings.Repeat("c", 64), RelativePath: "users/" + alice.ID + "/tasks/" + task.ID + "/outputs/out_test/out_test.txt", CreatedAt: now})
	if err != nil || output.ID != "out_test" {
		t.Fatalf("output=%+v err=%v", output, err)
	}
	if err := s.FinishTask(ctx, task.ID, "completed", "done", "", "", now.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	finished, _ := s.TaskForUser(ctx, alice.ID, task.ID)
	if finished.Status != "completed" || finished.ResultText != "done" || finished.AttemptCount != 1 {
		t.Fatalf("finished=%+v", finished)
	}
	attempts, err := s.ListTaskAttempts(ctx, alice.ID, task.ID)
	if err != nil || len(attempts) != 1 || attempts[0].Prompt != task.Prompt || attempts[0].ResultText != "done" {
		t.Fatalf("attempts=%+v err=%v", attempts, err)
	}
	continued, err := s.ContinueTask(ctx, alice.ID, task.ID, "Please correct the document format", now.Add(4*time.Minute))
	if err != nil || continued.Status != "queued" || continued.AttemptCount != 2 || continued.SessionKey != finished.SessionKey {
		t.Fatalf("continued=%+v err=%v", continued, err)
	}
	claimedAgain, err := s.ClaimNextTask(ctx, now.Add(5*time.Minute))
	if err != nil || claimedAgain.RunPrompt != "Please correct the document format" {
		t.Fatalf("continued claim=%+v err=%v", claimedAgain, err)
	}
	if err := s.FinishTask(ctx, task.ID, "completed", "corrected", "", "", now.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	attempts, err = s.ListTaskAttempts(ctx, alice.ID, task.ID)
	if err != nil || len(attempts) != 2 || attempts[0].Sequence != 2 || attempts[0].Prompt != "Please correct the document format" {
		t.Fatalf("continued attempts=%+v err=%v", attempts, err)
	}
	usage, err := s.UserStorageBytes(ctx, alice.ID)
	if err != nil || usage != MaxTaskInputBytes+20 {
		t.Fatalf("usage=%d err=%v", usage, err)
	}
}

func TestRunningTasksBecomeInterruptedOnStartupRecovery(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	user, _ := s.CreateUser(ctx, "recovery.user", testPasswordHash, now)
	task, _ := s.CreateTask(ctx, user.ID, "Recovery", "Wait", "", now)
	_, _ = s.QueueTask(ctx, user.ID, task.ID, now)
	_, _ = s.ClaimNextTask(ctx, now)
	count, err := s.RecoverInterruptedTasks(ctx, now.Add(time.Minute))
	if err != nil || count != 1 {
		t.Fatalf("recover count=%d err=%v", count, err)
	}
	recovered, _ := s.TaskForUser(ctx, user.ID, task.ID)
	if recovered.Status != "interrupted" || recovered.ErrorCode != "service_restarted" {
		t.Fatalf("recovered=%+v", recovered)
	}
}
