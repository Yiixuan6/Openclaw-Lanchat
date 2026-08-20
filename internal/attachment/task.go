package attachment

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	ErrOutputLimit       = errors.New("task output exceeds remaining storage quota")
	ErrUnsafeOutput      = errors.New("unsafe task output")
	ErrUnsupportedOutput = errors.New("unsupported task output type")
)

type ImportedOutput struct {
	ID           string
	DisplayName  string
	Extension    string
	MediaType    string
	SizeBytes    int64
	SHA256       string
	RelativePath string
}

var taskTextMediaTypes = map[string]string{
	".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".json": "application/json",
	".html": "text/html; charset=utf-8", ".htm": "text/html; charset=utf-8",
	".xml": "application/xml", ".yaml": "application/yaml", ".yml": "application/yaml",
	".toml": "application/toml", ".ini": "text/plain; charset=utf-8",
	".log": "text/plain; charset=utf-8", ".sql": "application/sql",
	".py": "text/plain; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".ts": "text/plain; charset=utf-8", ".tsx": "text/plain; charset=utf-8",
	".jsx": "text/javascript; charset=utf-8", ".go": "text/plain; charset=utf-8",
	".rs": "text/plain; charset=utf-8", ".java": "text/plain; charset=utf-8",
	".c": "text/plain; charset=utf-8", ".h": "text/plain; charset=utf-8",
	".cpp": "text/plain; charset=utf-8", ".hpp": "text/plain; charset=utf-8",
	".cs": "text/plain; charset=utf-8", ".php": "text/plain; charset=utf-8",
	".rb": "text/plain; charset=utf-8", ".sh": "text/plain; charset=utf-8",
	".ps1": "text/plain; charset=utf-8",
}

var taskCodeExtensions = map[string]bool{
	".py": true, ".js": true, ".ts": true, ".tsx": true, ".jsx": true,
	".go": true, ".rs": true, ".java": true, ".c": true, ".h": true,
	".cpp": true, ".hpp": true, ".cs": true, ".php": true, ".rb": true,
	".sh": true, ".ps1": true, ".sql": true,
}

var taskImageMediaTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png",
	".gif": "image/gif", ".webp": "image/webp", ".heic": "image/heic",
	".heif": "image/heif",
}

// SaveTaskInput applies the chat upload validation and quota policy plus the
// task-only text, code, presentation and image formats, then stores the file
// in a task-owned namespace. Input files are never executed.
func (m *Manager) SaveTaskInput(ctx context.Context, userID, taskID, filename string, source io.Reader, currentUsage int64) (SavedFile, error) {
	if !safeID(userID) || !safeID(taskID) {
		return SavedFile{}, ErrUnsafePath
	}
	displayName, extension, err := normalizeTaskInputFilename(filename)
	if err != nil {
		return SavedFile{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	temporary, err := os.CreateTemp(filepath.Join(m.root, ".tmp"), "task-input-*.part")
	if err != nil {
		return SavedFile{}, fmt.Errorf("create task input temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	removeTemporary := true
	defer func() {
		_ = temporary.Close()
		if removeTemporary {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		return SavedFile{}, err
	}

	digest := sha256.New()
	written, err := io.CopyBuffer(io.MultiWriter(temporary, digest), io.LimitReader(&contextReader{ctx: ctx, reader: source}, m.limits.MaxUploadBytes+1), make([]byte, 128*1024))
	if err != nil {
		return SavedFile{}, fmt.Errorf("receive task input: %w", err)
	}
	if written == 0 {
		return SavedFile{}, ErrEmptyFile
	}
	if written > m.limits.MaxUploadBytes {
		return SavedFile{}, ErrFileTooLarge
	}
	if currentUsage < 0 || currentUsage > m.limits.UserQuotaBytes-written {
		return SavedFile{}, ErrQuotaExceeded
	}
	if err := temporary.Sync(); err != nil {
		return SavedFile{}, err
	}
	if err := temporary.Close(); err != nil {
		return SavedFile{}, err
	}
	mediaType, mode, warning, err := m.validateTaskInput(temporaryPath, extension, written)
	if err != nil {
		return SavedFile{}, err
	}
	id, err := newID()
	if err != nil {
		return SavedFile{}, err
	}
	relativePath := filepath.Join("users", userID, "tasks", taskID, "inputs", id, id+extension)
	finalPath, err := m.resolve(relativePath)
	if err != nil {
		return SavedFile{}, err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o700); err != nil {
		return SavedFile{}, err
	}
	if err := os.Chmod(filepath.Dir(finalPath), 0o700); err != nil {
		return SavedFile{}, err
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return SavedFile{}, err
	}
	removeTemporary = false
	if err := os.Chmod(finalPath, 0o600); err != nil {
		_ = os.Remove(finalPath)
		return SavedFile{}, err
	}
	return SavedFile{ID: id, DisplayName: displayName, Extension: extension, MediaType: mediaType,
		SizeBytes: written, SHA256: hex.EncodeToString(digest.Sum(nil)), RelativePath: filepath.ToSlash(relativePath),
		ProcessingMode: mode, Warning: warning}, nil
}

func (m *Manager) validateTaskInput(filename, extension string, size int64) (string, string, string, error) {
	if mediaType, ok := taskTextMediaTypes[extension]; ok {
		return validateTaskTextInput(filename, extension, mediaType, size)
	}
	if mediaType, ok := taskImageMediaTypes[extension]; ok {
		return validateTaskImageInput(filename, extension, mediaType)
	}
	if extension != ".pptx" {
		return m.validate(filename, extension, size)
	}
	return m.validate(filename, extension, size)
}

func validateTaskTextInput(filename, extension, mediaType string, size int64) (string, string, string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", "", "", err
	}
	const sampleLimit = 1024 * 1024
	data, readErr := io.ReadAll(io.LimitReader(file, sampleLimit))
	_ = file.Close()
	if readErr != nil || bytes.IndexByte(data, 0) >= 0 {
		return "", "", "", ErrSignatureMismatch
	}
	utf8Sample := data
	if size > sampleLimit {
		for trim := 0; trim < 3 && !utf8.Valid(utf8Sample) && len(utf8Sample) > 0; trim++ {
			utf8Sample = utf8Sample[:len(utf8Sample)-1]
		}
	}
	if !utf8.Valid(utf8Sample) {
		return "", "", "", ErrSignatureMismatch
	}
	if extension == ".json" && size <= sampleLimit && !json.Valid(data) {
		return "", "", "", ErrSignatureMismatch
	}
	warning := ""
	if taskCodeExtensions[extension] {
		warning = "代码或脚本文件仅作为文本资料，系统不会执行"
	}
	return mediaType, "direct", warning, nil
}

func validateTaskImageInput(filename, extension, mediaType string) (string, string, string, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", "", "", err
	}
	header := make([]byte, 12)
	n, readErr := io.ReadFull(file, header)
	_ = file.Close()
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return "", "", "", readErr
	}
	header = header[:n]
	valid := false
	switch extension {
	case ".jpg", ".jpeg":
		valid = bytes.HasPrefix(header, []byte{0xff, 0xd8, 0xff})
	case ".png":
		valid = bytes.HasPrefix(header, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a})
	case ".gif":
		valid = bytes.HasPrefix(header, []byte("GIF87a")) || bytes.HasPrefix(header, []byte("GIF89a"))
	case ".webp":
		valid = len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP"
	case ".heic", ".heif":
		if len(header) >= 12 && string(header[4:8]) == "ftyp" {
			brand := string(header[8:12])
			valid = brand == "heic" || brand == "heix" || brand == "hevc" || brand == "hevx" || brand == "mif1" || brand == "msf1"
		}
	}
	if !valid {
		return "", "", "", ErrSignatureMismatch
	}
	return mediaType, "stored_only", "图片可能无法被当前模型读取或处理", nil
}

func (m *Manager) RemoveTaskFile(relativePath string) error {
	resolved, err := m.resolve(relativePath)
	if err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(relativePath)), "/")
	if len(parts) != 7 || parts[0] != "users" || parts[2] != "tasks" ||
		(parts[4] != "inputs" && parts[4] != "outputs") || !safeID(parts[1]) || !safeID(parts[3]) || !safeID(parts[5]) {
		return ErrUnsafePath
	}
	if err := os.Remove(resolved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Dir(resolved)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return m.pruneEmpty(filepath.Dir(filepath.Dir(resolved)), 3)
}

// RemoveConversationOutput removes one generated assistant file from the
// fixed users/<user>/conversations/<conversation>/outputs/<message> layout.
func (m *Manager) RemoveConversationOutput(relativePath string) error {
	resolved, err := m.resolve(relativePath)
	if err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(relativePath)), "/")
	if len(parts) != 8 || parts[0] != "users" || parts[2] != "conversations" || parts[4] != "outputs" ||
		!safeID(parts[1]) || !safeID(parts[3]) || !safeID(parts[5]) || !safeID(parts[6]) {
		return ErrUnsafePath
	}
	if err := os.Remove(resolved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Remove(filepath.Dir(resolved)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return m.pruneEmpty(filepath.Dir(filepath.Dir(resolved)), 4)
}

func (m *Manager) RemoveTaskTree(userID, taskID string) error {
	if !safeID(userID) || !safeID(taskID) {
		return ErrUnsafePath
	}
	resolved, err := m.resolve(filepath.Join("users", userID, "tasks", taskID))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(resolved); err != nil {
		return fmt.Errorf("remove task files: %w", err)
	}
	return m.pruneEmpty(filepath.Dir(resolved), 2)
}

func (m *Manager) PruneConversationTree(userID, conversationID string) error {
	if !safeID(userID) || !safeID(conversationID) {
		return ErrUnsafePath
	}
	resolved, err := m.resolve(filepath.Join("users", userID, "conversations", conversationID))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(resolved); err != nil {
		return fmt.Errorf("remove conversation files: %w", err)
	}
	return m.pruneEmpty(filepath.Dir(resolved), 2)
}

// RemoveUserTree permanently removes files owned by one exact LAN Chat user.
// The generated user ID is validated before resolving the fixed users/<id>
// layout, so this operation cannot target the storage root or another user.
func (m *Manager) RemoveUserTree(userID string) error {
	if !safeID(userID) {
		return ErrUnsafePath
	}
	resolved, err := m.resolve(filepath.Join("users", userID))
	if err != nil {
		return err
	}
	if err := os.RemoveAll(resolved); err != nil {
		return fmt.Errorf("remove user files: %w", err)
	}
	return m.pruneEmpty(filepath.Dir(resolved), 1)
}

func (m *Manager) pruneEmpty(directory string, levels int) error {
	for index := 0; index < levels; index++ {
		relative, err := filepath.Rel(m.root, directory)
		if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return nil
		}
		if err := os.Remove(directory); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				directory = filepath.Dir(directory)
				continue
			}
			return nil // non-empty is expected
		}
		directory = filepath.Dir(directory)
	}
	return nil
}

// ImportTaskOutputs copies regular files from one exact exchange output
// directory into application-owned storage. Links and nested paths are never
// followed. Partial imports are rolled back on error.
func (m *Manager) ImportTaskOutputs(ctx context.Context, exchangeOutputDir, userID, taskID string, remainingQuotaBytes int64) ([]ImportedOutput, error) {
	if !safeID(userID) || !safeID(taskID) || remainingQuotaBytes < 1 {
		return nil, ErrUnsafeOutput
	}
	return m.importOutputs(ctx, exchangeOutputDir, remainingQuotaBytes, "task-output-", func(id, extension string) string {
		return filepath.Join("users", userID, "tasks", taskID, "outputs", id, id+extension)
	}, m.RemoveTaskFile)
}

// ImportConversationOutputs applies the same validation and quota policy as
// task outputs, but stores files under the owning assistant message.
func (m *Manager) ImportConversationOutputs(ctx context.Context, exchangeOutputDir, userID, conversationID, messageID string, remainingQuotaBytes int64) ([]ImportedOutput, error) {
	if !safeID(userID) || !safeID(conversationID) || !safeID(messageID) || remainingQuotaBytes < 1 {
		return nil, ErrUnsafeOutput
	}
	return m.importOutputs(ctx, exchangeOutputDir, remainingQuotaBytes, "chat-output-", func(id, extension string) string {
		return filepath.Join("users", userID, "conversations", conversationID, "outputs", messageID, id, id+extension)
	}, m.RemoveConversationOutput)
}

func (m *Manager) importOutputs(ctx context.Context, exchangeOutputDir string, remainingQuotaBytes int64, temporaryPrefix string, destination func(id, extension string) string, remove func(string) error) ([]ImportedOutput, error) {
	info, err := os.Lstat(exchangeOutputDir)
	if err != nil {
		return nil, fmt.Errorf("inspect exchange output directory: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrUnsafeOutput
	}
	entries, err := os.ReadDir(exchangeOutputDir)
	if err != nil {
		return nil, err
	}
	imported := make([]ImportedOutput, 0, len(entries))
	rollback := func() {
		for _, item := range imported {
			_ = remove(item.RelativePath)
		}
	}
	var total int64
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			rollback()
			return nil, err
		}
		if entry.IsDir() {
			rollback()
			return nil, ErrUnsafeOutput
		}
		sourcePath := filepath.Join(exchangeOutputDir, entry.Name())
		fileInfo, err := os.Lstat(sourcePath)
		if err != nil || !fileInfo.Mode().IsRegular() || fileInfo.Mode()&os.ModeSymlink != 0 || fileLinkCount(fileInfo) != 1 {
			rollback()
			return nil, ErrUnsafeOutput
		}
		if fileInfo.Size() <= 0 || total > remainingQuotaBytes || fileInfo.Size() > remainingQuotaBytes-total {
			rollback()
			return nil, ErrOutputLimit
		}
		total += fileInfo.Size()
		displayName, extension, err := normalizeOutputFilename(entry.Name())
		if err != nil {
			rollback()
			return nil, err
		}
		id, err := randomFileID("out")
		if err != nil {
			rollback()
			return nil, err
		}
		relativePath := destination(id, extension)
		finalPath, err := m.resolve(relativePath)
		if err != nil {
			rollback()
			return nil, err
		}
		if err := os.MkdirAll(filepath.Dir(finalPath), 0o700); err != nil {
			rollback()
			return nil, err
		}
		temporary, err := os.CreateTemp(filepath.Join(m.root, ".tmp"), temporaryPrefix+"*.part")
		if err != nil {
			rollback()
			return nil, err
		}
		temporaryPath := temporary.Name()
		digest := sha256.New()
		source, err := os.Open(sourcePath)
		var written int64
		if err == nil {
			openedInfo, statErr := source.Stat()
			if statErr != nil || !openedInfo.Mode().IsRegular() || openedInfo.Size() != fileInfo.Size() ||
				fileLinkCount(openedInfo) != 1 || !os.SameFile(fileInfo, openedInfo) {
				err = ErrUnsafeOutput
			}
		}
		if err == nil {
			written, err = io.CopyBuffer(io.MultiWriter(temporary, digest), &contextReader{ctx: ctx, reader: io.LimitReader(source, fileInfo.Size()+1)}, make([]byte, 256*1024))
		}
		if source != nil {
			_ = source.Close()
		}
		if err == nil && written != fileInfo.Size() {
			err = errors.New("task output changed during import")
		}
		if err == nil {
			err = temporary.Sync()
		}
		closeErr := temporary.Close()
		if err == nil {
			err = closeErr
		}
		var mediaType string
		if err == nil {
			var validatedName, validatedExtension string
			validatedName, validatedExtension, mediaType, err = m.validateOutput(temporaryPath, displayName, written)
			if err == nil && (validatedName != displayName || validatedExtension != extension) {
				err = ErrUnsafeOutput
			}
		}
		if err == nil {
			err = os.Rename(temporaryPath, finalPath)
		}
		if err != nil {
			_ = os.Remove(temporaryPath)
			rollback()
			return nil, err
		}
		if err := os.Chmod(finalPath, 0o600); err != nil {
			_ = os.Remove(finalPath)
			rollback()
			return nil, err
		}
		imported = append(imported, ImportedOutput{ID: id, DisplayName: displayName, Extension: extension,
			MediaType: mediaType, SizeBytes: fileInfo.Size(), SHA256: hex.EncodeToString(digest.Sum(nil)), RelativePath: filepath.ToSlash(relativePath)})
	}
	return imported, nil
}

func (m *Manager) validateOutput(filename, originalName string, size int64) (string, string, string, error) {
	name, extension, err := normalizeOutputFilename(originalName)
	if err != nil {
		return "", "", "", err
	}
	switch extension {
	case ".pdf", ".docx", ".xlsx", ".zip":
		media, _, _, err := m.validate(filename, extension, size)
		return name, extension, media, err
	case ".txt", ".md", ".csv", ".json":
		file, err := os.Open(filename)
		if err != nil {
			return "", "", "", err
		}
		const sampleLimit = 1024 * 1024
		data, readErr := io.ReadAll(io.LimitReader(file, sampleLimit))
		_ = file.Close()
		if readErr != nil || bytes.IndexByte(data, 0) >= 0 {
			return "", "", "", ErrSignatureMismatch
		}
		utf8Sample := data
		if size > sampleLimit {
			// The sample can end in the middle of a multibyte rune. Removing at
			// most three trailing bytes distinguishes that boundary case from
			// invalid UTF-8 elsewhere in the sample.
			for trim := 0; trim < 3 && !utf8.Valid(utf8Sample) && len(utf8Sample) > 0; trim++ {
				utf8Sample = utf8Sample[:len(utf8Sample)-1]
			}
		}
		if !utf8.Valid(utf8Sample) {
			return "", "", "", ErrSignatureMismatch
		}
		if extension == ".json" && size <= sampleLimit && !json.Valid(data) {
			return "", "", "", ErrSignatureMismatch
		}
		media := map[string]string{".txt": "text/plain; charset=utf-8", ".md": "text/markdown; charset=utf-8", ".csv": "text/csv; charset=utf-8", ".json": "application/json"}[extension]
		return name, extension, media, nil
	case ".png", ".jpg", ".jpeg", ".webp":
		file, err := os.Open(filename)
		if err != nil {
			return "", "", "", err
		}
		header := make([]byte, 12)
		n, _ := io.ReadFull(file, header)
		_ = file.Close()
		header = header[:n]
		valid := extension == ".png" && bytes.HasPrefix(header, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}) ||
			(extension == ".jpg" || extension == ".jpeg") && bytes.HasPrefix(header, []byte{0xff, 0xd8, 0xff}) ||
			extension == ".webp" && len(header) >= 12 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP"
		if !valid {
			return "", "", "", ErrSignatureMismatch
		}
		media := map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp"}[extension]
		return name, extension, media, nil
	default:
		return "", "", "", ErrUnsupportedOutput
	}
}

func normalizeOutputFilename(filename string) (string, string, error) {
	if !utf8.ValidString(filename) {
		return "", "", ErrInvalidFilename
	}
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if base == "" || base == "." || base == ".." {
		return "", "", ErrInvalidFilename
	}
	extension := strings.ToLower(path.Ext(base))
	allowed := map[string]bool{".pdf": true, ".docx": true, ".xlsx": true, ".zip": true, ".txt": true, ".md": true, ".csv": true, ".json": true, ".png": true, ".jpg": true, ".jpeg": true, ".webp": true}
	if !allowed[extension] {
		return "", "", ErrUnsupportedOutput
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	runes := make([]rune, 0, 160)
	for _, char := range stem {
		if unicode.IsControl(char) || strings.ContainsRune(`<>:"/\|?*`, char) {
			char = '_'
		}
		runes = append(runes, char)
		if len(runes) >= 160 {
			break
		}
	}
	clean := strings.Trim(strings.TrimSpace(string(runes)), ".")
	if clean == "" {
		clean = "output"
	}
	return clean + extension, extension, nil
}

func normalizeTaskInputFilename(filename string) (string, string, error) {
	if !utf8.ValidString(filename) {
		return "", "", ErrInvalidFilename
	}
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if base == "" || base == "." || base == ".." {
		return "", "", ErrInvalidFilename
	}
	extension := strings.ToLower(path.Ext(base))
	if _, ok := taskTextMediaTypes[extension]; !ok {
		if _, imageOK := taskImageMediaTypes[extension]; !imageOK && extension != ".pptx" {
			return normalizeFilename(filename)
		}
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	runes := make([]rune, 0, 160)
	for _, char := range stem {
		if unicode.IsControl(char) || strings.ContainsRune(`<>:"/\|?*`, char) {
			char = '_'
		}
		runes = append(runes, char)
		if len(runes) >= 160 {
			break
		}
	}
	clean := strings.Trim(strings.TrimSpace(string(runes)), ".")
	if clean == "" {
		clean = "input"
	}
	return clean + extension, extension, nil
}

func randomFileID(prefix string) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", err
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(random), nil
}
