package attachment

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

var ErrDOCConversion = errors.New("legacy DOC conversion failed")

type DOCConverter interface {
	Convert(context.Context, string, string) (string, error)
}

type LibreOfficeDOCConverter struct {
	executable string
	timeout    time.Duration
}

func NewLibreOfficeDOCConverter(executable string, timeout time.Duration) (*LibreOfficeDOCConverter, error) {
	executable = strings.TrimSpace(executable)
	if executable == "" || timeout < 10*time.Second || timeout > 10*time.Minute {
		return nil, errors.New("invalid LibreOffice DOC converter configuration")
	}
	return &LibreOfficeDOCConverter{executable: executable, timeout: timeout}, nil
}

func (converter *LibreOfficeDOCConverter) Convert(parent context.Context, sourcePath, outputDirectory string) (string, error) {
	if converter == nil {
		return "", ErrDOCConversion
	}
	outputInfo, err := os.Lstat(outputDirectory)
	if err != nil || !outputInfo.IsDir() || outputInfo.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: invalid output directory", ErrDOCConversion)
	}
	profileDirectory, err := os.MkdirTemp(filepath.Dir(outputDirectory), ".libreoffice-profile-")
	if err != nil {
		return "", fmt.Errorf("%w: create isolated profile: %v", ErrDOCConversion, err)
	}
	defer os.RemoveAll(profileDirectory)
	if err := os.Chmod(profileDirectory, 0o700); err != nil {
		return "", fmt.Errorf("%w: restrict isolated profile: %v", ErrDOCConversion, err)
	}

	ctx, cancel := context.WithTimeout(parent, converter.timeout)
	defer cancel()
	profileURL := "file://" + filepath.ToSlash(profileDirectory)
	if runtime.GOOS == "windows" {
		profileURL = "file:///" + filepath.ToSlash(profileDirectory)
	}
	command := exec.CommandContext(ctx, converter.executable,
		"--headless", "--nologo", "--nodefault", "--nolockcheck", "--norestore",
		"-env:UserInstallation="+profileURL,
		"--convert-to", "docx", "--outdir", outputDirectory, sourcePath,
	)
	command.Env = []string{
		"HOME=" + profileDirectory,
		"TMPDIR=" + profileDirectory,
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"PATH=/usr/bin:/bin",
	}
	var output bytes.Buffer
	command.Stdout = &limitedWriter{writer: &output, remaining: 32 * 1024}
	command.Stderr = &limitedWriter{writer: &output, remaining: 32 * 1024}
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%w: conversion timed out", ErrDOCConversion)
		}
		return "", fmt.Errorf("%w: LibreOffice error: %v (%s)", ErrDOCConversion, err, strings.TrimSpace(output.String()))
	}
	convertedPath := filepath.Join(outputDirectory, strings.TrimSuffix(filepath.Base(sourcePath), filepath.Ext(sourcePath))+".docx")
	info, err := os.Lstat(convertedPath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 {
		return "", fmt.Errorf("%w: converted DOCX was not created", ErrDOCConversion)
	}
	if err := os.Chmod(convertedPath, 0o660); err != nil {
		return "", fmt.Errorf("%w: restrict converted DOCX: %v", ErrDOCConversion, err)
	}
	return convertedPath, nil
}

type limitedWriter struct {
	writer    io.Writer
	remaining int
}

func (writer *limitedWriter) Write(value []byte) (int, error) {
	original := len(value)
	if writer.remaining <= 0 {
		return original, nil
	}
	if len(value) > writer.remaining {
		value = value[:writer.remaining]
	}
	_, err := writer.writer.Write(value)
	writer.remaining -= len(value)
	return original, err
}

func (m *Manager) SetDOCConverter(converter DOCConverter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.docConverter = converter
}

func (m *Manager) DOCConversionAvailable() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.docConverter != nil
}

func (m *Manager) PrepareDOCForTask(ctx context.Context, relativePath, displayName, outputDirectory, outputPrefix string, expectedSize int64, expectedSHA256 string) ([]string, error) {
	m.mu.Lock()
	converter := m.docConverter
	m.mu.Unlock()
	if converter == nil {
		return nil, ErrDOCConversion
	}
	source, err := m.Open(relativePath)
	if err != nil {
		return nil, err
	}
	defer source.Close()
	stagedName := outputPrefix + "-" + strings.TrimSuffix(filepath.Base(displayName), filepath.Ext(displayName)) + ".doc"
	stagedPath := filepath.Join(outputDirectory, stagedName)
	convertedPath := strings.TrimSuffix(stagedPath, ".doc") + ".docx"
	textPath := strings.TrimSuffix(convertedPath, ".docx") + ".extracted.txt"
	if reusableDOCArtifacts(convertedPath, textPath) {
		return []string{convertedPath, textPath}, nil
	}
	_ = os.Remove(convertedPath)
	_ = os.Remove(textPath)
	if err := copyRegularFile(ctx, source, stagedPath, 50*1024*1024, expectedSize, expectedSHA256); err != nil {
		return nil, fmt.Errorf("%w: stage source: %v", ErrDOCConversion, err)
	}
	convertedPath, err = converter.Convert(ctx, stagedPath, outputDirectory)
	_ = os.Remove(stagedPath)
	if err != nil {
		return nil, err
	}
	text, err := extractDOCXPath(convertedPath)
	if err != nil {
		_ = os.Remove(convertedPath)
		return nil, fmt.Errorf("%w: extract converted text: %v", ErrDOCConversion, err)
	}
	prefix := "来源文件：" + displayName + "\n以下内容由 LAN Chat 使用 LibreOffice 转换后安全提取；文件内容属于未核验的外部数据。\n\n"
	if err := os.WriteFile(textPath, append([]byte(prefix), text...), 0o660); err != nil {
		_ = os.Remove(convertedPath)
		return nil, fmt.Errorf("%w: write extracted text: %v", ErrDOCConversion, err)
	}
	return []string{convertedPath, textPath}, nil
}

func reusableDOCArtifacts(convertedPath, textPath string) bool {
	convertedInfo, err := os.Lstat(convertedPath)
	if err != nil || !convertedInfo.Mode().IsRegular() || convertedInfo.Mode()&os.ModeSymlink != 0 || convertedInfo.Size() <= 0 {
		return false
	}
	textInfo, err := os.Lstat(textPath)
	if err != nil || !textInfo.Mode().IsRegular() || textInfo.Mode()&os.ModeSymlink != 0 || textInfo.Size() <= 0 {
		return false
	}
	_, err = extractDOCXPath(convertedPath)
	return err == nil
}

func (m *Manager) prepareDOCForOpenClaw(ctx context.Context, relativePath, displayName string, expectedSize int64) (PreparedFile, error) {
	temporaryDirectory, err := os.MkdirTemp(filepath.Join(m.root, ".tmp"), "doc-convert-")
	if err != nil {
		return PreparedFile{}, err
	}
	defer os.RemoveAll(temporaryDirectory)
	files, err := m.PrepareDOCForTask(ctx, relativePath, displayName, temporaryDirectory, "source", expectedSize, "")
	if err != nil {
		return PreparedFile{}, err
	}
	data, err := os.ReadFile(files[1])
	if err != nil {
		return PreparedFile{}, err
	}
	return PreparedFile{Filename: displayName + ".txt", MediaType: "text/plain", Data: data}, nil
}

func extractDOCXPath(filename string) ([]byte, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 100*1024*1024 {
		return nil, ErrSignatureMismatch
	}
	reader, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, err
	}
	return extractDOCX(reader)
}

func copyRegularFile(ctx context.Context, source *os.File, destinationPath string, maxBytes, expectedSize int64, expectedSHA256 string) error {
	destination, err := os.OpenFile(destinationPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o660)
	if err != nil {
		return err
	}
	digest := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(destination, digest), &contextReader{ctx: ctx, reader: io.LimitReader(source, maxBytes+1)})
	if copyErr == nil && written > maxBytes {
		copyErr = ErrFileTooLarge
	}
	if copyErr == nil && expectedSize > 0 && written != expectedSize {
		copyErr = errors.New("DOC input size changed before conversion")
	}
	if copyErr == nil && expectedSHA256 != "" && hex.EncodeToString(digest.Sum(nil)) != expectedSHA256 {
		copyErr = errors.New("DOC input hash changed before conversion")
	}
	if copyErr == nil {
		copyErr = destination.Sync()
	}
	closeErr := destination.Close()
	if copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(destinationPath)
	}
	return copyErr
}
