package attachment

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTaskInputAcceptsUTF8TextAndRejectsBinarySpoof(t *testing.T) {
	manager := testManager(t, nil)
	content := []byte("验收编号：LC-TXT\n合计：81\n")
	saved, err := manager.SaveTaskInput(context.Background(), "usr_text", "tsk_text", "input.txt", bytes.NewReader(content), 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Extension != ".txt" || saved.MediaType != "text/plain; charset=utf-8" || saved.ProcessingMode != "direct" || saved.SizeBytes != int64(len(content)) {
		t.Fatalf("saved=%+v", saved)
	}
	stored, err := manager.Open(saved.RelativePath)
	if err != nil {
		t.Fatal(err)
	}
	storedContent, err := io.ReadAll(stored)
	_ = stored.Close()
	if err != nil || !bytes.Equal(storedContent, content) {
		t.Fatalf("stored=%q err=%v", storedContent, err)
	}

	_, err = manager.SaveTaskInput(context.Background(), "usr_text", "tsk_spoof", "binary.txt", bytes.NewReader([]byte{'a', 0, 'b'}), 0)
	if !errors.Is(err, ErrSignatureMismatch) {
		t.Fatalf("binary text error=%v", err)
	}
}

func TestTaskInputAcceptsTextCodeAndPresentationFormats(t *testing.T) {
	manager := testManager(t, nil)
	for index, test := range []struct {
		name    string
		content []byte
		warning string
	}{
		{name: "notes.md", content: []byte("# 验收\n正文\n")},
		{name: "data.json", content: []byte(`{"status":"ok"}`)},
		{name: "script.py", content: []byte("print('input only')\n"), warning: "不会执行"},
	} {
		saved, err := manager.SaveTaskInput(context.Background(), "usr_formats", fmt.Sprintf("tsk_%d", index), test.name, bytes.NewReader(test.content), 0)
		if err != nil {
			t.Fatalf("save %s: %v", test.name, err)
		}
		if saved.ProcessingMode != "direct" || (test.warning != "" && !strings.Contains(saved.Warning, test.warning)) {
			t.Fatalf("saved %s: %+v", test.name, saved)
		}
	}

	pptx := zipBytes(t, map[string]string{
		"[Content_Types].xml":  "<Types/>",
		"ppt/presentation.xml": "<p:presentation/>",
	})
	saved, err := manager.SaveTaskInput(context.Background(), "usr_formats", "tsk_pptx", "slides.pptx", bytes.NewReader(pptx), 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Extension != ".pptx" || !strings.Contains(saved.MediaType, "presentationml") || !strings.Contains(saved.Warning, "Agent") {
		t.Fatalf("pptx=%+v", saved)
	}
}

func TestTaskInputAcceptsSupportedImagesWithModelWarning(t *testing.T) {
	manager := testManager(t, nil)
	images := []struct {
		name  string
		media string
		data  []byte
	}{
		{name: "photo.jpeg", media: "image/jpeg", data: []byte{0xff, 0xd8, 0xff, 0xe0}},
		{name: "chart.png", media: "image/png", data: []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}},
		{name: "motion.gif", media: "image/gif", data: []byte("GIF89a")},
		{name: "screen.webp", media: "image/webp", data: []byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'E', 'B', 'P'}},
		{name: "camera.heic", media: "image/heic", data: []byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 'h', 'e', 'i', 'c'}},
		{name: "camera.heif", media: "image/heif", data: []byte{0, 0, 0, 12, 'f', 't', 'y', 'p', 'm', 'i', 'f', '1'}},
	}
	for index, test := range images {
		saved, err := manager.SaveTaskInput(context.Background(), "usr_images", fmt.Sprintf("tsk_%d", index), test.name, bytes.NewReader(test.data), 0)
		if err != nil {
			t.Fatalf("save %s: %v", test.name, err)
		}
		if saved.MediaType != test.media || saved.ProcessingMode != "stored_only" || !strings.Contains(saved.Warning, "当前模型") {
			t.Fatalf("saved %s: %+v", test.name, saved)
		}
	}

	_, err := manager.SaveTaskInput(context.Background(), "usr_images", "tsk_spoof", "fake.png", bytes.NewReader([]byte("not an image")), 0)
	if !errors.Is(err, ErrSignatureMismatch) {
		t.Fatalf("spoofed image error=%v", err)
	}
}

func TestTaskOutputImportAcceptsSafeFilesAndRejectsNestedContent(t *testing.T) {
	manager := testManager(t, nil)
	exchange := t.TempDir()
	if err := os.WriteFile(filepath.Join(exchange, "result.txt"), []byte("verified result\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputs, err := manager.ImportTaskOutputs(context.Background(), exchange, "usr_task", "tsk_one", 2048)
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs=%+v err=%v", outputs, err)
	}
	if outputs[0].DisplayName != "result.txt" || !strings.HasPrefix(outputs[0].RelativePath, "users/usr_task/tasks/tsk_one/outputs/out_") {
		t.Fatalf("output=%+v", outputs[0])
	}
	stored, err := manager.Open(outputs[0].RelativePath)
	if err != nil {
		t.Fatal(err)
	}
	stored.Close()

	unsafe := t.TempDir()
	if err := os.Mkdir(filepath.Join(unsafe, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ImportTaskOutputs(context.Background(), unsafe, "usr_task", "tsk_two", 2048); !errors.Is(err, ErrUnsafeOutput) {
		t.Fatalf("nested output=%v", err)
	}
}

func TestConversationOutputImportUsesAssistantMessageNamespace(t *testing.T) {
	manager := testManager(t, nil)
	exchange := t.TempDir()
	if err := os.WriteFile(filepath.Join(exchange, "answer.txt"), []byte("complete answer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputs, err := manager.ImportConversationOutputs(context.Background(), exchange, "usr_chat", "cnv_chat", "msg_assistant", 2048)
	if err != nil || len(outputs) != 1 {
		t.Fatalf("outputs=%+v err=%v", outputs, err)
	}
	wantPrefix := "users/usr_chat/conversations/cnv_chat/outputs/msg_assistant/out_"
	if outputs[0].DisplayName != "answer.txt" || !strings.HasPrefix(outputs[0].RelativePath, wantPrefix) {
		t.Fatalf("output=%+v", outputs[0])
	}
	if err := manager.RemoveConversationOutput(outputs[0].RelativePath); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Open(outputs[0].RelativePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed output open error=%v", err)
	}
}

func TestTaskOutputImportRejectsSpoofedAndExecutableFiles(t *testing.T) {
	manager := testManager(t, nil)
	spoofed := t.TempDir()
	if err := os.WriteFile(filepath.Join(spoofed, "fake.pdf"), []byte("not pdf"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ImportTaskOutputs(context.Background(), spoofed, "usr_task", "tsk_spoof", 2048); !errors.Is(err, ErrSignatureMismatch) {
		t.Fatalf("spoofed PDF=%v", err)
	}
	executable := t.TempDir()
	if err := os.WriteFile(filepath.Join(executable, "run.exe"), []byte("MZ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.ImportTaskOutputs(context.Background(), executable, "usr_task", "tsk_exec", 2048); !errors.Is(err, ErrUnsupportedOutput) {
		t.Fatalf("executable=%v", err)
	}
}

func TestTaskOutputImportUsesRemainingAccountQuotaAsOnlyCapacityLimit(t *testing.T) {
	manager := testManager(t, nil)
	exchange := t.TempDir()
	if err := os.WriteFile(filepath.Join(exchange, "a.txt"), []byte("123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(exchange, "b.txt"), []byte("abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := manager.ImportTaskOutputs(context.Background(), exchange, "usr_quota", "tsk_quota", 10)
	if !errors.Is(err, ErrOutputLimit) {
		t.Fatalf("quota error=%v", err)
	}
	storedTask := filepath.Join(manager.root, "users", "usr_quota", "tasks", "tsk_quota")
	if _, statErr := os.Stat(storedTask); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("partial output remained: %v", statErr)
	}
}

func TestTaskOutputImportStreamsOver100MiB(t *testing.T) {
	manager := testManager(t, nil)
	exchange := t.TempDir()
	const outputSize = int64(101 * 1024 * 1024)
	path := filepath.Join(exchange, "large-result.pdf")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("%PDF-1.7\n")); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Truncate(outputSize); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	outputs, err := manager.ImportTaskOutputs(context.Background(), exchange, "usr_large", "tsk_large", 200*1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != 1 || outputs[0].SizeBytes != outputSize {
		t.Fatalf("outputs=%+v", outputs)
	}
	info, err := os.Stat(filepath.Join(manager.root, filepath.FromSlash(outputs[0].RelativePath)))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != outputSize {
		t.Fatalf("stored size=%d want=%d", info.Size(), outputSize)
	}
}

func TestTaskOutputImportHasNoTaskSpecificFileCountLimit(t *testing.T) {
	manager := testManager(t, nil)
	exchange := t.TempDir()
	const outputCount = 25
	for index := 0; index < outputCount; index++ {
		name := fmt.Sprintf("result-%02d.txt", index)
		if err := os.WriteFile(filepath.Join(exchange, name), []byte("ok\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	outputs, err := manager.ImportTaskOutputs(context.Background(), exchange, "usr_many", "tsk_many", 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	if len(outputs) != outputCount {
		t.Fatalf("output count=%d want=%d", len(outputs), outputCount)
	}
}
