package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const MaxMemoryBytes = 8 * 1024

var userIDPattern = regexp.MustCompile(`^usr_[A-Za-z0-9_-]+$`)
var revisionIDPattern = regexp.MustCompile(`^(\d{6})-\d{8}T\d{6}\.\d{9}Z\.md$`)

type Revision struct {
	ID        string    `json:"id"`
	Version   int64     `json:"version"`
	CreatedAt time.Time `json:"createdAt"`
}

type Files struct {
	usersRoot string
}

func NewFiles(storageRoot string) (*Files, error) {
	if strings.TrimSpace(storageRoot) == "" {
		return nil, errors.New("memory storage root is required")
	}
	absRoot, err := filepath.Abs(storageRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve memory storage root: %w", err)
	}
	usersRoot := filepath.Join(absRoot, "users")
	if err := ensurePrivateDirectory(usersRoot); err != nil {
		return nil, err
	}
	return &Files{usersRoot: usersRoot}, nil
}

func (files *Files) Read(userID string) (string, error) {
	directory, err := files.memoryDirectory(userID, false)
	if err != nil {
		return "", err
	}
	if directory == "" {
		return "", nil
	}
	path := filepath.Join(directory, "MEMORY.md")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect account memory: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || fileLinkCount(info) != 1 {
		return "", errors.New("account memory is not a safe regular file")
	}
	if info.Size() > MaxMemoryBytes {
		return "", errors.New("account memory exceeds size limit")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read account memory: %w", err)
	}
	if !utf8.Valid(content) {
		return "", errors.New("account memory is not valid UTF-8")
	}
	return string(content), nil
}

func (files *Files) Write(userID, content string, previousVersion int64, now time.Time) (string, error) {
	content = strings.TrimSpace(content)
	if content == "" || len([]byte(content)) > MaxMemoryBytes || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return "", errors.New("invalid account memory content")
	}
	directory, err := files.memoryDirectory(userID, true)
	if err != nil {
		return "", err
	}
	revisions := filepath.Join(directory, "revisions")
	if err := ensurePrivateDirectory(revisions); err != nil {
		return "", err
	}
	current := filepath.Join(directory, "MEMORY.md")
	temporary, err := os.CreateTemp(directory, ".memory-*.tmp")
	if err != nil {
		return "", fmt.Errorf("create account memory temporary file: %w", err)
	}
	temporaryPath := temporary.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(temporaryPath)
		}
	}()
	if err := temporary.Chmod(0o600); err != nil {
		_ = temporary.Close()
		return "", err
	}
	if _, err := io.WriteString(temporary, content+"\n"); err != nil {
		_ = temporary.Close()
		return "", fmt.Errorf("write account memory temporary file: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return "", fmt.Errorf("sync account memory temporary file: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return "", fmt.Errorf("close account memory temporary file: %w", err)
	}

	var revisionPath string
	if info, statErr := os.Lstat(current); statErr == nil {
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || fileLinkCount(info) != 1 {
			return "", errors.New("existing account memory is unsafe")
		}
		revisionPath = filepath.Join(revisions, fmt.Sprintf("%06d-%s.md", previousVersion, now.UTC().Format("20060102T150405.000000000Z")))
		if err := os.Rename(current, revisionPath); err != nil {
			return "", fmt.Errorf("archive previous account memory: %w", err)
		}
		_ = os.Chmod(revisionPath, 0o600)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", fmt.Errorf("inspect existing account memory: %w", statErr)
	}
	if err := os.Rename(temporaryPath, current); err != nil {
		if revisionPath != "" {
			_ = os.Rename(revisionPath, current)
		}
		return "", fmt.Errorf("install account memory: %w", err)
	}
	cleanup = false
	if err := os.Chmod(current, 0o600); err != nil {
		return "", fmt.Errorf("restrict account memory permissions: %w", err)
	}
	digest := sha256.Sum256([]byte(content + "\n"))
	return hex.EncodeToString(digest[:]), nil
}

func (files *Files) Clear(userID string, previousVersion int64, now time.Time) (bool, error) {
	directory, err := files.memoryDirectory(userID, true)
	if err != nil {
		return false, err
	}
	revisions := filepath.Join(directory, "revisions")
	if err := ensurePrivateDirectory(revisions); err != nil {
		return false, err
	}
	current := filepath.Join(directory, "MEMORY.md")
	info, err := os.Lstat(current)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("inspect account memory before clear: %w", err)
	}
	if !safeMemoryFile(info) {
		return false, errors.New("existing account memory is unsafe")
	}
	revisionPath := filepath.Join(revisions, fmt.Sprintf("%06d-%s.md", previousVersion, now.UTC().Format("20060102T150405.000000000Z")))
	if err := os.Rename(current, revisionPath); err != nil {
		return false, fmt.Errorf("archive cleared account memory: %w", err)
	}
	if err := os.Chmod(revisionPath, 0o600); err != nil {
		return false, fmt.Errorf("restrict cleared memory revision permissions: %w", err)
	}
	return true, nil
}

func (files *Files) ListRevisions(userID string) ([]Revision, error) {
	directory, err := files.memoryDirectory(userID, false)
	if err != nil || directory == "" {
		return nil, err
	}
	revisionsPath := filepath.Join(directory, "revisions")
	info, err := os.Lstat(revisionsPath)
	if errors.Is(err, os.ErrNotExist) {
		return []Revision{}, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("account memory revisions directory is unsafe")
	}
	entries, err := os.ReadDir(revisionsPath)
	if err != nil {
		return nil, fmt.Errorf("list account memory revisions: %w", err)
	}
	result := make([]Revision, 0, len(entries))
	for _, entry := range entries {
		matches := revisionIDPattern.FindStringSubmatch(entry.Name())
		if len(matches) != 2 {
			continue
		}
		entryInfo, err := entry.Info()
		if err != nil || !safeMemoryFile(entryInfo) || entryInfo.Size() > MaxMemoryBytes {
			return nil, errors.New("account memory revision is unsafe")
		}
		version, err := strconv.ParseInt(matches[1], 10, 64)
		if err != nil {
			return nil, errors.New("account memory revision version is invalid")
		}
		result = append(result, Revision{ID: entry.Name(), Version: version, CreatedAt: entryInfo.ModTime().UTC()})
	}
	sort.Slice(result, func(left, right int) bool { return result[left].CreatedAt.After(result[right].CreatedAt) })
	return result, nil
}

func (files *Files) ReadRevision(userID, revisionID string) (string, error) {
	if !revisionIDPattern.MatchString(revisionID) || filepath.Base(revisionID) != revisionID {
		return "", errors.New("invalid account memory revision id")
	}
	directory, err := files.memoryDirectory(userID, false)
	if err != nil || directory == "" {
		return "", errors.New("account memory revision not found")
	}
	revisionsPath := filepath.Join(directory, "revisions")
	revisionsInfo, err := os.Lstat(revisionsPath)
	if err != nil || !revisionsInfo.IsDir() || revisionsInfo.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("account memory revisions directory is unsafe")
	}
	path := filepath.Join(revisionsPath, revisionID)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", errors.New("account memory revision not found")
	}
	if err != nil || !safeMemoryFile(info) || info.Size() > MaxMemoryBytes {
		return "", errors.New("account memory revision is unsafe")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read account memory revision: %w", err)
	}
	if !utf8.Valid(content) {
		return "", errors.New("account memory revision is not valid UTF-8")
	}
	return string(content), nil
}

func safeMemoryFile(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 && fileLinkCount(info) == 1
}

func (files *Files) memoryDirectory(userID string, create bool) (string, error) {
	if !userIDPattern.MatchString(userID) {
		return "", errors.New("invalid account memory user id")
	}
	userDirectory := filepath.Join(files.usersRoot, userID)
	memoryDirectory := filepath.Join(userDirectory, "memory")
	if create {
		for _, directory := range []string{userDirectory, memoryDirectory} {
			if err := ensurePrivateDirectory(directory); err != nil {
				return "", err
			}
		}
		return memoryDirectory, nil
	}
	for _, directory := range []string{files.usersRoot, userDirectory, memoryDirectory} {
		info, err := os.Lstat(directory)
		if errors.Is(err, os.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("account memory directory is unsafe")
		}
	}
	return memoryDirectory, nil
}

func ensurePrivateDirectory(path string) error {
	if err := os.MkdirAll(path, 0o700); err != nil {
		return fmt.Errorf("create private memory directory: %w", err)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("private memory directory is unsafe")
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("restrict private memory directory permissions: %w", err)
	}
	return nil
}
