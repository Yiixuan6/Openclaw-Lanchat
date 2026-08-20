package attachment

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

const openClawDirectFileLimit = 5 * 1024 * 1024

var (
	ErrEmptyFile         = errors.New("file is empty")
	ErrFileTooLarge      = errors.New("file exceeds upload limit")
	ErrQuotaExceeded     = errors.New("user storage quota exceeded")
	ErrInvalidFilename   = errors.New("invalid filename")
	ErrUnsupportedType   = errors.New("unsupported file type")
	ErrSignatureMismatch = errors.New("file signature does not match extension")
	ErrUnsafeArchive     = errors.New("archive violates safety limits")
	ErrUnsafePath        = errors.New("unsafe storage path")
)

type Limits struct {
	MaxUploadBytes        int64
	MaxMessageUploadBytes int64
	UserQuotaBytes        int64
	ZipMaxExpandedBytes   int64
	ZipMaxEntries         int
	ZipMaxDepth           int
}

func DefaultLimits() Limits {
	return Limits{
		MaxUploadBytes:        50 * 1024 * 1024,
		MaxMessageUploadBytes: 150 * 1024 * 1024,
		UserQuotaBytes:        20 * 1024 * 1024 * 1024,
		ZipMaxExpandedBytes:   500 * 1024 * 1024,
		ZipMaxEntries:         2000,
		ZipMaxDepth:           2,
	}
}

type Manager struct {
	root         string
	limits       Limits
	mu           sync.Mutex
	docConverter DOCConverter
}

type SavedFile struct {
	ID             string
	DisplayName    string
	Extension      string
	MediaType      string
	SizeBytes      int64
	SHA256         string
	RelativePath   string
	ProcessingMode string
	Warning        string
}

func NewManager(root string, limits Limits) (*Manager, error) {
	if strings.TrimSpace(root) == "" {
		return nil, errors.New("attachment storage root is required")
	}
	if limits.MaxUploadBytes < 1 || limits.MaxMessageUploadBytes < limits.MaxUploadBytes ||
		limits.MaxMessageUploadBytes > 3*limits.MaxUploadBytes || limits.UserQuotaBytes < limits.MaxUploadBytes ||
		limits.ZipMaxExpandedBytes < limits.MaxUploadBytes || limits.ZipMaxEntries < 1 ||
		limits.ZipMaxDepth < 0 || limits.ZipMaxDepth > 8 {
		return nil, errors.New("invalid attachment limits")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("resolve attachment root: %w", err)
	}
	if err := os.MkdirAll(filepath.Join(absRoot, ".tmp"), 0o700); err != nil {
		return nil, fmt.Errorf("create attachment temporary directory: %w", err)
	}
	if err := os.Chmod(filepath.Join(absRoot, ".tmp"), 0o700); err != nil {
		return nil, fmt.Errorf("restrict attachment temporary directory: %w", err)
	}
	return &Manager{root: absRoot, limits: limits}, nil
}

func (m *Manager) Limits() Limits {
	return m.limits
}

func (m *Manager) Save(ctx context.Context, userID, conversationID, filename string, source io.Reader, currentUsage int64) (SavedFile, error) {
	if !safeID(userID) || !safeID(conversationID) {
		return SavedFile{}, ErrUnsafePath
	}
	displayName, extension, err := normalizeFilename(filename)
	if err != nil {
		return SavedFile{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	temporary, err := os.CreateTemp(filepath.Join(m.root, ".tmp"), "upload-*.part")
	if err != nil {
		return SavedFile{}, fmt.Errorf("create upload temporary file: %w", err)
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
		return SavedFile{}, fmt.Errorf("restrict upload temporary file: %w", err)
	}

	digest := sha256.New()
	reader := &contextReader{ctx: ctx, reader: source}
	written, err := io.CopyBuffer(io.MultiWriter(temporary, digest), io.LimitReader(reader, m.limits.MaxUploadBytes+1), make([]byte, 128*1024))
	if err != nil {
		return SavedFile{}, fmt.Errorf("receive upload: %w", err)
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
		return SavedFile{}, fmt.Errorf("sync upload temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return SavedFile{}, fmt.Errorf("close upload temporary file: %w", err)
	}

	mediaType, processingMode, warning, err := m.validate(temporaryPath, extension, written)
	if err != nil {
		return SavedFile{}, err
	}
	id, err := newID()
	if err != nil {
		return SavedFile{}, err
	}
	storedName := id + extension
	relativePath := filepath.Join("users", userID, "conversations", conversationID, "uploads", id, storedName)
	finalPath, err := m.resolve(relativePath)
	if err != nil {
		return SavedFile{}, err
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o700); err != nil {
		return SavedFile{}, fmt.Errorf("create attachment directory: %w", err)
	}
	if err := os.Chmod(filepath.Dir(finalPath), 0o700); err != nil {
		return SavedFile{}, fmt.Errorf("restrict attachment directory: %w", err)
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return SavedFile{}, fmt.Errorf("commit attachment file: %w", err)
	}
	removeTemporary = false
	if err := os.Chmod(finalPath, 0o600); err != nil {
		_ = os.Remove(finalPath)
		return SavedFile{}, fmt.Errorf("restrict attachment file: %w", err)
	}
	return SavedFile{
		ID: id, DisplayName: displayName, Extension: extension,
		MediaType: mediaType, SizeBytes: written,
		SHA256: hex.EncodeToString(digest.Sum(nil)), RelativePath: filepath.ToSlash(relativePath),
		ProcessingMode: processingMode, Warning: warning,
	}, nil
}

func (m *Manager) Open(relativePath string) (*os.File, error) {
	resolved, err := m.resolve(relativePath)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(resolved)
	if err != nil {
		return nil, fmt.Errorf("open attachment: %w", err)
	}
	return file, nil
}

func (m *Manager) Remove(relativePath string) error {
	resolved, err := m.resolve(relativePath)
	if err != nil {
		return err
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(relativePath)), "/")
	if len(parts) != 7 || parts[0] != "users" || parts[2] != "conversations" ||
		parts[4] != "uploads" || !safeID(parts[1]) || !safeID(parts[3]) || !safeID(parts[5]) {
		return ErrUnsafePath
	}
	if err := os.Remove(resolved); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove attachment file: %w", err)
	}
	if err := os.Remove(filepath.Dir(resolved)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove attachment directory: %w", err)
	}
	return nil
}

func (m *Manager) resolve(relativePath string) (string, error) {
	if relativePath == "" || filepath.IsAbs(relativePath) || filepath.VolumeName(relativePath) != "" {
		return "", ErrUnsafePath
	}
	clean := filepath.Clean(filepath.FromSlash(relativePath))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", ErrUnsafePath
	}
	resolved := filepath.Join(m.root, clean)
	relative, err := filepath.Rel(m.root, resolved)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return "", ErrUnsafePath
	}
	return resolved, nil
}

func (m *Manager) validate(filename, extension string, size int64) (string, string, string, error) {
	if mediaType, ok := taskImageMediaTypes[extension]; ok {
		return validateTaskImageInput(filename, extension, mediaType)
	}
	file, err := os.Open(filename)
	if err != nil {
		return "", "", "", fmt.Errorf("open upload for validation: %w", err)
	}
	var header [8]byte
	n, readErr := io.ReadFull(file, header[:])
	_ = file.Close()
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return "", "", "", fmt.Errorf("read upload signature: %w", readErr)
	}
	signature := header[:n]

	switch extension {
	case ".pdf":
		if !bytes.HasPrefix(signature, []byte("%PDF-")) {
			return "", "", "", ErrSignatureMismatch
		}
		if size <= openClawDirectFileLimit {
			return "application/pdf", "direct", "", nil
		}
		return "application/pdf", "stored_only", "文件超过 AI 5 MiB 直接读取限制，已安全保存但暂不交给 AI 读取", nil
	case ".doc", ".xls":
		oleHeader := []byte{0xd0, 0xcf, 0x11, 0xe0, 0xa1, 0xb1, 0x1a, 0xe1}
		if !bytes.Equal(signature, oleHeader) {
			return "", "", "", ErrSignatureMismatch
		}
		patterns := [][]byte{utf16LE("WordDocument"), utf16LE("Workbook"), utf16LE("Book"), utf16LE("VBA")}
		found, err := scanPatterns(filename, patterns)
		if err != nil {
			return "", "", "", err
		}
		if extension == ".doc" && !found[0] {
			return "", "", "", ErrSignatureMismatch
		}
		if extension == ".xls" && !found[1] && !found[2] {
			return "", "", "", ErrSignatureMismatch
		}
		warning := "旧版 Office 二进制格式已安全保存，暂不交给 AI 读取"
		if found[3] {
			warning += "；检测到可能的宏内容，系统不会执行"
		}
		if extension == ".doc" {
			if m.docConverter != nil {
				warning = "旧版 DOC 将由 LAN Chat 使用 LibreOffice 安全转换后交给 AI 读取"
				if found[3] {
					warning += "；检测到可能的宏内容，系统不会执行宏"
				}
				return "application/msword", "extractable", warning, nil
			}
			return "application/msword", "stored_only", warning, nil
		}
		return "application/vnd.ms-excel", "stored_only", warning, nil
	case ".docx", ".xlsx", ".pptx", ".zip":
		if len(signature) < 4 || !(bytes.Equal(signature[:4], []byte{'P', 'K', 3, 4}) ||
			bytes.Equal(signature[:4], []byte{'P', 'K', 5, 6}) || bytes.Equal(signature[:4], []byte{'P', 'K', 7, 8})) {
			return "", "", "", ErrSignatureMismatch
		}
		inspection, err := m.inspectArchive(filename, size, extension)
		if err != nil {
			return "", "", "", err
		}
		warning := strings.Join(inspection.warnings, "；")
		switch extension {
		case ".docx":
			if !inspection.hasContentTypes || !inspection.hasWordDocument {
				return "", "", "", ErrSignatureMismatch
			}
			mode := "extractable"
			if inspection.hasMacro {
				mode = "stored_only"
				warning = joinWarning(warning, "检测到宏内容，系统不会执行且暂不交给 AI 读取")
			}
			return "application/vnd.openxmlformats-officedocument.wordprocessingml.document", mode, warning, nil
		case ".xlsx":
			if !inspection.hasContentTypes || !inspection.hasWorkbook {
				return "", "", "", ErrSignatureMismatch
			}
			mode := "extractable"
			if inspection.hasMacro {
				mode = "stored_only"
				warning = joinWarning(warning, "检测到宏内容，系统不会执行且暂不交给 AI 读取")
			}
			return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", mode, warning, nil
		case ".pptx":
			if !inspection.hasContentTypes || !inspection.hasPresentation {
				return "", "", "", ErrSignatureMismatch
			}
			mode := "stored_only"
			if inspection.hasMacro {
				warning = joinWarning(warning, "检测到宏内容，系统不会执行")
			}
			warning = joinWarning(warning, "演示文稿能否读取取决于当前 Agent 工具")
			return "application/vnd.openxmlformats-officedocument.presentationml.presentation", mode, warning, nil
		default:
			return "application/zip", "stored_only", warning, nil
		}
	default:
		return "", "", "", ErrUnsupportedType
	}
}

type archiveInspection struct {
	entries          int
	expandedBytes    uint64
	hasContentTypes  bool
	hasWordDocument  bool
	hasWorkbook      bool
	hasPresentation  bool
	hasMacro         bool
	warnings         []string
	executableWarned bool
}

func (m *Manager) inspectArchive(filename string, size int64, extension string) (archiveInspection, error) {
	file, err := os.Open(filename)
	if err != nil {
		return archiveInspection{}, fmt.Errorf("open archive: %w", err)
	}
	defer file.Close()
	reader, err := zip.NewReader(file, size)
	if err != nil {
		return archiveInspection{}, ErrSignatureMismatch
	}
	inspection := archiveInspection{}
	if err := m.inspectZipReader(reader, 0, extension, &inspection); err != nil {
		return archiveInspection{}, err
	}
	return inspection, nil
}

func (m *Manager) inspectZipReader(reader *zip.Reader, depth int, containerExtension string, state *archiveInspection) error {
	localContentTypes := false
	localWordDocument := false
	localWorkbook := false
	localPresentation := false
	for _, entry := range reader.File {
		state.entries++
		if state.entries > m.limits.ZipMaxEntries {
			return ErrUnsafeArchive
		}
		cleanName, ok := safeArchiveName(entry.Name)
		if !ok || entry.Flags&1 != 0 {
			return ErrUnsafeArchive
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		if entry.UncompressedSize64 > uint64(m.limits.ZipMaxExpandedBytes)-state.expandedBytes {
			return ErrUnsafeArchive
		}
		state.expandedBytes += entry.UncompressedSize64
		if entry.UncompressedSize64 > 0 && entry.CompressedSize64 == 0 {
			return ErrUnsafeArchive
		}
		if entry.UncompressedSize64 > 1024*1024 && entry.UncompressedSize64/entry.CompressedSize64 > 200 {
			return ErrUnsafeArchive
		}
		lowerName := strings.ToLower(cleanName)
		switch lowerName {
		case "[content_types].xml":
			localContentTypes = true
		case "word/document.xml":
			localWordDocument = true
		case "xl/workbook.xml":
			localWorkbook = true
		case "ppt/presentation.xml":
			localPresentation = true
		}
		if strings.Contains(lowerName, "vbaproject.bin") || strings.Contains(lowerName, "_vba_project") {
			state.hasMacro = true
		}
		if isExecutableName(lowerName) && !state.executableWarned {
			state.warnings = append(state.warnings, "压缩包包含潜在可执行内容，系统不会执行")
			state.executableWarned = true
		}
		nestedExtension := strings.ToLower(path.Ext(lowerName))
		if nestedExtension == ".zip" || nestedExtension == ".docx" || nestedExtension == ".xlsx" || nestedExtension == ".pptx" {
			if depth >= m.limits.ZipMaxDepth || entry.UncompressedSize64 > uint64(m.limits.MaxUploadBytes) {
				return ErrUnsafeArchive
			}
			if err := m.inspectNested(entry, depth+1, nestedExtension, state); err != nil {
				return err
			}
		}
	}
	if containerExtension == ".docx" && (!localContentTypes || !localWordDocument) {
		return ErrSignatureMismatch
	}
	if containerExtension == ".xlsx" && (!localContentTypes || !localWorkbook) {
		return ErrSignatureMismatch
	}
	if containerExtension == ".pptx" && (!localContentTypes || !localPresentation) {
		return ErrSignatureMismatch
	}
	if depth == 0 {
		state.hasContentTypes = localContentTypes
		state.hasWordDocument = localWordDocument
		state.hasWorkbook = localWorkbook
		state.hasPresentation = localPresentation
	}
	return nil
}

func (m *Manager) inspectNested(entry *zip.File, depth int, extension string, state *archiveInspection) error {
	source, err := entry.Open()
	if err != nil {
		return ErrUnsafeArchive
	}
	defer source.Close()
	temporary, err := os.CreateTemp(filepath.Join(m.root, ".tmp"), "nested-*.zip")
	if err != nil {
		return fmt.Errorf("create nested archive temporary file: %w", err)
	}
	name := temporary.Name()
	defer func() {
		_ = temporary.Close()
		_ = os.Remove(name)
	}()
	written, err := io.CopyBuffer(temporary, io.LimitReader(source, m.limits.MaxUploadBytes+1), make([]byte, 64*1024))
	if err != nil || written > m.limits.MaxUploadBytes {
		return ErrUnsafeArchive
	}
	if _, err := temporary.Seek(0, io.SeekStart); err != nil {
		return ErrUnsafeArchive
	}
	reader, err := zip.NewReader(temporary, written)
	if err != nil {
		return ErrUnsafeArchive
	}
	return m.inspectZipReader(reader, depth, extension, state)
}

func normalizeFilename(filename string) (string, string, error) {
	if !utf8.ValidString(filename) {
		return "", "", ErrInvalidFilename
	}
	base := path.Base(strings.ReplaceAll(strings.TrimSpace(filename), "\\", "/"))
	if base == "" || base == "." || base == ".." {
		return "", "", ErrInvalidFilename
	}
	extension := strings.ToLower(path.Ext(base))
	allowed := map[string]bool{
		".doc": true, ".docx": true, ".pdf": true, ".xls": true, ".xlsx": true, ".zip": true,
		".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true, ".heic": true, ".heif": true,
	}
	if !allowed[extension] {
		return "", "", ErrUnsupportedType
	}
	stem := strings.TrimSuffix(base, path.Ext(base))
	var normalized []rune
	for _, char := range stem {
		if unicode.IsControl(char) || strings.ContainsRune(`<>:"/\|?*`, char) {
			char = '_'
		}
		normalized = append(normalized, char)
		if len(normalized) >= 160 {
			break
		}
	}
	cleanStem := strings.Trim(strings.TrimSpace(string(normalized)), ".")
	if cleanStem == "" {
		cleanStem = "file"
	}
	return cleanStem + extension, extension, nil
}

func safeArchiveName(name string) (string, bool) {
	if name == "" || strings.ContainsRune(name, 0) || strings.Contains(name, "\\") {
		return "", false
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || strings.Contains(clean, ":") {
		return "", false
	}
	return clean, true
}

func safeID(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z') && !(char >= 'A' && char <= 'Z') &&
			!(char >= '0' && char <= '9') && char != '_' && char != '-' {
			return false
		}
	}
	return true
}

func newID() (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate attachment id: %w", err)
	}
	return "att_" + base64.RawURLEncoding.EncodeToString(random), nil
}

func utf16LE(value string) []byte {
	encoded := make([]byte, 0, len(value)*2)
	for _, char := range []byte(value) {
		encoded = append(encoded, char, 0)
	}
	return encoded
}

func scanPatterns(filename string, patterns [][]byte) ([]bool, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, fmt.Errorf("open Office file for validation: %w", err)
	}
	defer file.Close()
	found := make([]bool, len(patterns))
	buffer := make([]byte, 64*1024)
	tail := make([]byte, 0, 64)
	for {
		n, readErr := file.Read(buffer)
		if n > 0 {
			combined := append(tail, buffer[:n]...)
			for index, pattern := range patterns {
				if !found[index] && bytes.Contains(combined, pattern) {
					found[index] = true
				}
			}
			keep := 64
			if len(combined) < keep {
				keep = len(combined)
			}
			tail = append(tail[:0], combined[len(combined)-keep:]...)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, fmt.Errorf("scan Office file: %w", readErr)
		}
	}
	return found, nil
}

func isExecutableName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".exe", ".dll", ".com", ".scr", ".msi", ".bat", ".cmd", ".ps1", ".sh", ".js", ".jar":
		return true
	default:
		return false
	}
}

func joinWarning(first, second string) string {
	if first == "" {
		return second
	}
	return first + "；" + second
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (reader *contextReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}
	return reader.reader.Read(buffer)
}
