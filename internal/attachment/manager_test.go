package attachment

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testManager(t *testing.T, mutate func(*Limits)) *Manager {
	t.Helper()
	limits := Limits{
		MaxUploadBytes: 1024 * 1024, MaxMessageUploadBytes: 3 * 1024 * 1024, UserQuotaBytes: 10 * 1024 * 1024,
		ZipMaxExpandedBytes: 5 * 1024 * 1024, ZipMaxEntries: 100, ZipMaxDepth: 2,
	}
	if mutate != nil {
		mutate(&limits)
	}
	manager, err := NewManager(t.TempDir(), limits)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return manager
}

func TestSavePDFNormalizesNameHashesAndRestrictsPath(t *testing.T) {
	manager := testManager(t, nil)
	content := []byte("%PDF-1.7\nminimal test payload")
	saved, err := manager.Save(context.Background(), "usr_owner", "cnv_private", "../预算：2026?.PDF", bytes.NewReader(content), 0)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if saved.DisplayName != "预算：2026_.pdf" || saved.Extension != ".pdf" || saved.MediaType != "application/pdf" || saved.ProcessingMode != "direct" {
		t.Fatalf("unexpected metadata: %+v", saved)
	}
	digest := sha256.Sum256(content)
	if saved.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("sha256=%q", saved.SHA256)
	}
	if strings.Contains(saved.RelativePath, "预算") || !strings.HasPrefix(saved.RelativePath, "users/usr_owner/conversations/cnv_private/uploads/att_") {
		t.Fatalf("unsafe relative path: %q", saved.RelativePath)
	}
	file, err := manager.Open(saved.RelativePath)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	roundTrip, _ := io.ReadAll(file)
	file.Close()
	if !bytes.Equal(roundTrip, content) {
		t.Fatal("stored content changed")
	}
	if _, err := manager.Open("../../secret"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected unsafe path rejection, got %v", err)
	}
	if err := manager.Remove(saved.RelativePath); err != nil {
		t.Fatalf("Remove: %v", err)
	}
}

func TestSaveRejectsOversizeQuotaAndSignatureMismatch(t *testing.T) {
	manager := testManager(t, func(limits *Limits) {
		limits.MaxUploadBytes = 64
		limits.MaxMessageUploadBytes = 128
		limits.UserQuotaBytes = 128
		limits.ZipMaxExpandedBytes = 128
	})
	if _, err := manager.Save(context.Background(), "usr_a", "cnv_a", "large.pdf", bytes.NewReader(append([]byte("%PDF-"), make([]byte, 80)...)), 0); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected size rejection, got %v", err)
	}
	if _, err := manager.Save(context.Background(), "usr_a", "cnv_a", "wrong.pdf", bytes.NewReader([]byte("not a PDF")), 0); !errors.Is(err, ErrSignatureMismatch) {
		t.Fatalf("expected signature rejection, got %v", err)
	}
	if _, err := manager.Save(context.Background(), "usr_a", "cnv_a", "quota.pdf", bytes.NewReader([]byte("%PDF-quota")), 125); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("expected quota rejection, got %v", err)
	}
}

func TestExactFiftyMiBUploadStreamsToDisk(t *testing.T) {
	const size = int64(50 * 1024 * 1024)
	manager := testManager(t, func(limits *Limits) {
		limits.MaxUploadBytes = size
		limits.MaxMessageUploadBytes = 3 * size
		limits.UserQuotaBytes = 4 * size
		limits.ZipMaxExpandedBytes = 10 * size
	})
	source := io.MultiReader(strings.NewReader("%PDF-"), io.LimitReader(zeroReader{}, size-5))
	saved, err := manager.Save(context.Background(), "usr_large", "cnv_large", "large.pdf", source, 0)
	if err != nil {
		t.Fatalf("Save 50 MiB: %v", err)
	}
	if saved.SizeBytes != size || saved.ProcessingMode != "stored_only" || !strings.Contains(saved.Warning, "5 MiB") {
		t.Fatalf("unexpected large upload metadata: %+v", saved)
	}
}

func TestOfficeZipValidationAndArchiveTraversalRejection(t *testing.T) {
	manager := testManager(t, nil)
	docx := zipBytes(t, map[string]string{
		"[Content_Types].xml": "<Types/>",
		"word/document.xml":   `<w:document xmlns:w="urn:w"><w:body><w:p><w:r><w:t>hello</w:t></w:r></w:p></w:body></w:document>`,
	})
	saved, err := manager.Save(context.Background(), "usr_a", "cnv_a", "report.docx", bytes.NewReader(docx), 0)
	if err != nil {
		t.Fatalf("save docx: %v", err)
	}
	if saved.ProcessingMode != "extractable" || !strings.Contains(saved.MediaType, "wordprocessingml") {
		t.Fatalf("unexpected docx metadata: %+v", saved)
	}
	prepared, err := manager.PrepareForOpenClaw(saved.RelativePath, saved.DisplayName, saved.Extension, saved.ProcessingMode, saved.SizeBytes)
	if err != nil {
		t.Fatalf("prepare docx: %v", err)
	}
	if prepared.MediaType != "text/plain" || !bytes.Contains(prepared.Data, []byte("hello")) || !bytes.Contains(prepared.Data, []byte("未核验")) {
		t.Fatalf("unexpected extracted DOCX: type=%s data=%q", prepared.MediaType, prepared.Data)
	}

	unsafeZip := zipBytes(t, map[string]string{"../escape.txt": "bad"})
	if _, err := manager.Save(context.Background(), "usr_a", "cnv_a", "unsafe.zip", bytes.NewReader(unsafeZip), saved.SizeBytes); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("expected traversal rejection, got %v", err)
	}
}

type fakeDOCConverter struct {
	docx  []byte
	calls *int
}

func (converter fakeDOCConverter) Convert(_ context.Context, sourcePath, outputDirectory string) (string, error) {
	if converter.calls != nil {
		(*converter.calls)++
	}
	destination := filepath.Join(outputDirectory, strings.TrimSuffix(filepath.Base(sourcePath), filepath.Ext(sourcePath))+".docx")
	return destination, os.WriteFile(destination, converter.docx, 0o660)
}

func TestLegacyDOCIsConvertedAndExtractedWhenConverterIsConfigured(t *testing.T) {
	manager := testManager(t, nil)
	docx := zipBytes(t, map[string]string{
		"[Content_Types].xml": `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"/>`,
		"word/document.xml":   `<w:document xmlns:w="urn:w"><w:body><w:p><w:r><w:t>转换后的中文正文</w:t></w:r></w:p></w:body></w:document>`,
	})
	conversionCalls := 0
	manager.SetDOCConverter(fakeDOCConverter{docx: docx, calls: &conversionCalls})
	doc := make([]byte, 4096)
	copy(doc, []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1})
	copy(doc[512:], utf16LE("WordDocument"))
	saved, err := manager.SaveTaskInput(context.Background(), "usr_doc", "tsk_doc", "legacy.doc", bytes.NewReader(doc), 0)
	if err != nil {
		t.Fatal(err)
	}
	if saved.ProcessingMode != "extractable" || !strings.Contains(saved.Warning, "LibreOffice") {
		t.Fatalf("saved=%+v", saved)
	}
	prepared, err := manager.PrepareForOpenClawContext(context.Background(), saved.RelativePath, saved.DisplayName, saved.Extension, saved.ProcessingMode, saved.SizeBytes)
	if err != nil || !strings.Contains(string(prepared.Data), "转换后的中文正文") {
		t.Fatalf("prepared=%q err=%v", prepared.Data, err)
	}
	taskDirectory := t.TempDir()
	files, err := manager.PrepareDOCForTask(context.Background(), saved.RelativePath, saved.DisplayName, taskDirectory, saved.ID, saved.SizeBytes, saved.SHA256)
	if err != nil || len(files) != 2 || filepath.Ext(files[0]) != ".docx" || !strings.HasSuffix(files[1], ".extracted.txt") {
		t.Fatalf("files=%v err=%v", files, err)
	}
	callsAfterFirstTaskPreparation := conversionCalls
	reused, err := manager.PrepareDOCForTask(context.Background(), saved.RelativePath, saved.DisplayName, taskDirectory, saved.ID, saved.SizeBytes, saved.SHA256)
	if err != nil || len(reused) != 2 || conversionCalls != callsAfterFirstTaskPreparation {
		t.Fatalf("reused=%v calls=%d err=%v", reused, conversionCalls, err)
	}
}

func TestArchiveLimitsAndExecutableWarning(t *testing.T) {
	manager := testManager(t, func(limits *Limits) {
		limits.ZipMaxEntries = 2
	})
	tooMany := zipBytes(t, map[string]string{"a.txt": "a", "b.txt": "b", "c.txt": "c"})
	if _, err := manager.Save(context.Background(), "usr_a", "cnv_a", "many.zip", bytes.NewReader(tooMany), 0); !errors.Is(err, ErrUnsafeArchive) {
		t.Fatalf("expected entry limit rejection, got %v", err)
	}

	manager = testManager(t, nil)
	executable := zipBytes(t, map[string]string{"docs/readme.txt": "safe", "tools/run.exe": "not executed"})
	saved, err := manager.Save(context.Background(), "usr_a", "cnv_a", "bundle.zip", bytes.NewReader(executable), 0)
	if err != nil {
		t.Fatalf("save executable archive: %v", err)
	}
	if !strings.Contains(saved.Warning, "不会执行") || saved.ProcessingMode != "stored_only" {
		t.Fatalf("missing executable warning: %+v", saved)
	}
}

func zipBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip entry: %v", err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatalf("write zip entry: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buffer.Bytes()
}

func TestRemoveDoesNotDeleteOutsideAttachmentLayout(t *testing.T) {
	manager := testManager(t, nil)
	outside := filepath.Join(manager.root, "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := manager.Remove("keep.txt"); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected layout rejection, got %v", err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file changed: %v", err)
	}
}

func TestRemoveUserTreeDeletesOnlyExactValidatedUser(t *testing.T) {
	manager := testManager(t, nil)
	targetUser := "usr_delete123"
	otherUser := "usr_keep456"
	targetFile := filepath.Join(
		manager.root,
		"users",
		targetUser,
		"tasks",
		"tsk_delete123",
		"outputs",
		"out_delete123",
		"result.txt",
	)
	otherFile := filepath.Join(
		manager.root,
		"users",
		otherUser,
		"conversations",
		"cnv_keep456",
		"uploads",
		"att_keep456",
		"keep.pdf",
	)
	for _, filename := range []string{targetFile, otherFile} {
		if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
			t.Fatalf("create user tree: %v", err)
		}
		if err := os.WriteFile(filename, []byte("test"), 0o600); err != nil {
			t.Fatalf("write user file: %v", err)
		}
	}

	if err := manager.RemoveUserTree("../" + otherUser); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("unsafe user ID was not rejected: %v", err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("unsafe deletion changed other user: %v", err)
	}
	if err := manager.RemoveUserTree(targetUser); err != nil {
		t.Fatalf("RemoveUserTree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(manager.root, "users", targetUser)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("target user tree still exists: %v", err)
	}
	if _, err := os.Stat(otherFile); err != nil {
		t.Fatalf("other user file changed: %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(buffer []byte) (int, error) {
	for index := range buffer {
		buffer[index] = 0
	}
	return len(buffer), nil
}
