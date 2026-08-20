package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFilesIsolateUsersAndCreateRevision(t *testing.T) {
	files, err := NewFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 8, 4, 12, 0, 0, 0, time.UTC)
	if _, err := files.Write("usr_alpha", "# 个人记忆\n\n- 喜欢简洁回答", 0, now); err != nil {
		t.Fatal(err)
	}
	if _, err := files.Write("usr_beta", "# 个人记忆\n\n- 使用中文", 0, now); err != nil {
		t.Fatal(err)
	}
	alpha, err := files.Read("usr_alpha")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := files.Read("usr_beta")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(alpha, "使用中文") || strings.Contains(beta, "喜欢简洁回答") {
		t.Fatal("account memories were mixed")
	}
	if _, err := files.Write("usr_alpha", "# 个人记忆\n\n- 喜欢详细回答", 1, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	revisionRoot := filepath.Join(files.usersRoot, "usr_alpha", "memory", "revisions")
	entries, err := os.ReadDir(revisionRoot)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("revision count=%d want 1", len(entries))
	}
	revisions, err := files.ListRevisions("usr_alpha")
	if err != nil || len(revisions) != 1 {
		t.Fatalf("list revisions=%+v err=%v", revisions, err)
	}
	previous, err := files.ReadRevision("usr_alpha", revisions[0].ID)
	if err != nil || !strings.Contains(previous, "喜欢简洁回答") {
		t.Fatalf("read previous revision=%q err=%v", previous, err)
	}
	cleared, err := files.Clear("usr_alpha", 2, now.Add(2*time.Second))
	if err != nil || !cleared {
		t.Fatalf("clear memory=%v err=%v", cleared, err)
	}
	current, err := files.Read("usr_alpha")
	if err != nil || current != "" {
		t.Fatalf("memory after clear=%q err=%v", current, err)
	}
}

func TestFilesRejectPathTraversalAndSymlink(t *testing.T) {
	files, err := NewFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Write("../escape", "unsafe", 0, time.Now()); err == nil {
		t.Fatal("path traversal was accepted")
	}
	if err := os.MkdirAll(filepath.Join(files.usersRoot, "usr_link"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, filepath.Join(files.usersRoot, "usr_link", "memory")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if _, err := files.Read("usr_link"); err == nil {
		t.Fatal("symlinked memory directory was accepted")
	}
}

func TestSanitizeCandidateRemovesSensitiveLines(t *testing.T) {
	value := sanitizeCandidate("# 个人记忆\n- 偏好中文\n- API token: abc123\n- 项目长期使用 Go")
	if strings.Contains(strings.ToLower(value), "token") || !strings.Contains(value, "偏好中文") {
		t.Fatalf("unexpected sanitized value: %q", value)
	}
}
