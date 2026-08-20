package httpapi

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"lan-chat/internal/attachment"
	"lan-chat/internal/store"
)

const multipartOverheadAllowance = 1024 * 1024

type outputDownloadRequest struct {
	AttachmentIDs []string `json:"attachmentIds"`
}

func (server *Server) handleListAttachments(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	attachments, err := server.store.ListAttachments(request.Context(), principal.UserID, conversationID)
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "list attachments", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"attachments": attachments})
}

func (server *Server) handleListConversationOutputs(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	outputs, err := server.store.ListConversationOutputs(request.Context(), principal.UserID, conversationID)
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "list conversation outputs", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"outputs": outputs})
}

func (server *Server) handleDownloadConversationOutputs(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	var input outputDownloadRequest
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	if len(input.AttachmentIDs) == 0 || len(input.AttachmentIDs) > store.MaxConversationOutputSelection {
		writeError(writer, http.StatusBadRequest, "invalid_output_selection", "请选择 1 至 50 个输出文件")
		return
	}
	seen := make(map[string]struct{}, len(input.AttachmentIDs))
	for _, outputID := range input.AttachmentIDs {
		if strings.TrimSpace(outputID) == "" {
			writeError(writer, http.StatusBadRequest, "invalid_output_selection", "输出文件选择无效")
			return
		}
		if _, exists := seen[outputID]; exists {
			writeError(writer, http.StatusBadRequest, "invalid_output_selection", "输出文件不能重复选择")
			return
		}
		seen[outputID] = struct{}{}
	}
	outputs, err := server.store.ConversationOutputsForUser(request.Context(), principal.UserID, conversationID, input.AttachmentIDs)
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusNotFound, "output_not_found", "输出文件不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "resolve conversation outputs", err)
		return
	}

	files := make([]*os.File, 0, len(outputs))
	closeFiles := func() {
		for _, file := range files {
			_ = file.Close()
		}
	}
	defer closeFiles()
	for _, output := range outputs {
		file, err := server.attachments.Open(output.RelativePath)
		if err != nil {
			server.internalError(writer, "open output for archive", err)
			return
		}
		info, err := file.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != output.SizeBytes {
			_ = file.Close()
			server.internalError(writer, "validate output for archive", errors.New("output file metadata mismatch"))
			return
		}
		files = append(files, file)
	}

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": "conversation-outputs.zip"})
	writer.Header().Set("Content-Type", "application/zip")
	writer.Header().Set("Content-Disposition", disposition)
	writer.Header().Set("Cache-Control", "private, no-store")
	archive := zip.NewWriter(writer)
	usedNames := make(map[string]int, len(outputs))
	for index, output := range outputs {
		entry, err := archive.CreateHeader(&zip.FileHeader{
			Name:   uniqueArchiveName(output.DisplayName, usedNames),
			Method: zip.Deflate,
		})
		if err != nil {
			server.logger.Error("create output archive entry failed", "attachment_id", output.ID, "error", err)
			_ = archive.Close()
			return
		}
		if _, err := io.Copy(entry, files[index]); err != nil {
			server.logger.Error("write output archive entry failed", "attachment_id", output.ID, "error", err)
			_ = archive.Close()
			return
		}
	}
	if err := archive.Close(); err != nil {
		server.logger.Error("close output archive failed", "conversation_id", conversationID, "error", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "chat.output.download", Outcome: "success", ClientIP: clientIP(request),
		ResourceID: conversationID, Details: fmt.Sprintf("count=%d", len(outputs)),
	})
}

func uniqueArchiveName(displayName string, used map[string]int) string {
	name := filepath.Base(strings.TrimSpace(displayName))
	if name == "" || name == "." {
		name = "output"
	}
	key := strings.ToLower(name)
	if used[key] == 0 {
		used[key] = 1
		return name
	}
	extension := filepath.Ext(name)
	stem := strings.TrimSuffix(name, extension)
	for suffix := used[key] + 1; ; suffix++ {
		candidate := fmt.Sprintf("%s (%d)%s", stem, suffix, extension)
		candidateKey := strings.ToLower(candidate)
		if used[candidateKey] == 0 {
			used[key] = suffix
			used[candidateKey] = 1
			return candidate
		}
	}
}

func (server *Server) handleUploadAttachment(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	if _, err := server.store.ConversationForUser(request.Context(), principal.UserID, conversationID); errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	} else if err != nil {
		server.internalError(writer, "find conversation for upload", err)
		return
	}

	limits := server.attachments.Limits()
	request.Body = http.MaxBytesReader(writer, request.Body, limits.MaxUploadBytes+multipartOverheadAllowance)
	multipartReader, err := request.MultipartReader()
	if err != nil {
		writeError(writer, http.StatusUnsupportedMediaType, "multipart_required", "上传必须使用 multipart/form-data")
		return
	}
	part, err := multipartReader.NextPart()
	if err != nil {
		writeError(writer, http.StatusBadRequest, "file_required", "请选择一个文件")
		return
	}
	defer part.Close()
	if part.FormName() != "file" || part.FileName() == "" {
		writeError(writer, http.StatusBadRequest, "file_required", "表单必须只包含名为 file 的文件")
		return
	}

	server.uploadMu.Lock()
	defer server.uploadMu.Unlock()
	currentUsage, err := server.store.UserStorageBytes(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "read user attachment quota", err)
		return
	}
	saved, err := server.attachments.Save(request.Context(), principal.UserID, conversationID, part.FileName(), part, currentUsage)
	if err != nil {
		server.writeAttachmentError(writer, err)
		return
	}
	if !compatibleUploadMIME(part.Header.Get("Content-Type"), saved.MediaType) {
		_ = server.attachments.Remove(saved.RelativePath)
		writeError(writer, http.StatusUnsupportedMediaType, "file_type_mismatch", "文件声明类型与实际内容不匹配")
		return
	}
	if extra, extraErr := multipartReader.NextPart(); extraErr == nil || (extra != nil && !errors.Is(extraErr, io.EOF)) {
		_ = server.attachments.Remove(saved.RelativePath)
		writeError(writer, http.StatusBadRequest, "single_file_required", "每次上传只能包含一个文件")
		return
	} else if extraErr != nil && !errors.Is(extraErr, io.EOF) {
		_ = server.attachments.Remove(saved.RelativePath)
		server.writeAttachmentError(writer, extraErr)
		return
	}

	record, err := server.store.CreateAttachment(request.Context(), store.Attachment{
		ID: saved.ID, UserID: principal.UserID, ConversationID: conversationID,
		DisplayName: saved.DisplayName, Extension: saved.Extension, MediaType: saved.MediaType,
		SizeBytes: saved.SizeBytes, SHA256: saved.SHA256, RelativePath: saved.RelativePath,
		ProcessingMode: saved.ProcessingMode, Warning: saved.Warning, CreatedAt: server.now(),
	})
	if err != nil {
		_ = server.attachments.Remove(saved.RelativePath)
		if errors.Is(err, store.ErrConversationNotFound) {
			writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
			return
		}
		server.internalError(writer, "persist attachment", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "attachment.upload", Outcome: "success", ClientIP: clientIP(request),
		ResourceID: record.ID,
		Details:    fmt.Sprintf("type=%s size=%d", record.Extension, record.SizeBytes),
	})
	writeJSON(writer, http.StatusCreated, map[string]any{"attachment": record})
}

func compatibleUploadMIME(declared, detected string) bool {
	declared = strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	detected = strings.ToLower(strings.TrimSpace(strings.Split(detected, ";")[0]))
	if declared == "" || declared == "application/octet-stream" {
		return true
	}
	if declared == detected {
		return true
	}
	return detected == "application/zip" && (declared == "application/x-zip-compressed" || declared == "multipart/x-zip")
}

func (server *Server) handleDownloadAttachment(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	attachmentID := request.PathValue("attachmentID")
	record, err := server.store.AttachmentForUser(request.Context(), principal.UserID, conversationID, attachmentID)
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusNotFound, "attachment_not_found", "文件不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find attachment for download", err)
		return
	}
	file, err := server.attachments.Open(record.RelativePath)
	if err != nil {
		server.internalError(writer, "open attachment for download", err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != record.SizeBytes {
		server.internalError(writer, "validate attachment for download", errors.New("attachment file metadata mismatch"))
		return
	}
	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": record.DisplayName})
	writer.Header().Set("Content-Type", record.MediaType)
	writer.Header().Set("Content-Disposition", disposition)
	writer.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(writer, request, record.DisplayName, info.ModTime(), file)
}

func (server *Server) handleDeleteAttachment(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	attachmentID := request.PathValue("attachmentID")
	record, err := server.store.DeleteUnattachedAttachment(request.Context(), principal.UserID, conversationID, attachmentID)
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusNotFound, "attachment_not_found", "文件不存在")
		return
	}
	if errors.Is(err, store.ErrAttachmentInUse) {
		writeError(writer, http.StatusConflict, "attachment_in_use", "已随消息发送的文件不能单独删除")
		return
	}
	if err != nil {
		server.internalError(writer, "delete attachment record", err)
		return
	}
	if err := server.attachments.Remove(record.RelativePath); err != nil {
		server.logger.Error("remove attachment file failed", "attachment_id", record.ID, "error", err)
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "attachment.delete", Outcome: "success", ClientIP: clientIP(request),
		ResourceID: record.ID,
	})
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) writeAttachmentError(writer http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, attachment.ErrEmptyFile):
		writeError(writer, http.StatusBadRequest, "empty_file", "不能上传空文件")
	case errors.Is(err, attachment.ErrFileTooLarge):
		writeError(writer, http.StatusRequestEntityTooLarge, "file_too_large", "单个文件不能超过 50 MiB")
	case errors.Is(err, attachment.ErrQuotaExceeded):
		writeError(writer, http.StatusRequestEntityTooLarge, "storage_quota_exceeded", "用户文件存储空间不足")
	case errors.Is(err, attachment.ErrUnsupportedType):
		writeError(writer, http.StatusUnsupportedMediaType, "unsupported_file_type", "仅支持 DOC、DOCX、PDF、XLS、XLSX、ZIP 和常见图片")
	case errors.Is(err, attachment.ErrInvalidFilename):
		writeError(writer, http.StatusBadRequest, "invalid_filename", "文件名无效")
	case errors.Is(err, attachment.ErrSignatureMismatch):
		writeError(writer, http.StatusUnsupportedMediaType, "file_type_mismatch", "文件内容与扩展名不匹配")
	case errors.Is(err, attachment.ErrUnsafeArchive):
		writeError(writer, http.StatusUnprocessableEntity, "unsafe_archive", "压缩包超过安全限制、已加密或包含危险路径")
	case errors.Is(err, http.ErrBodyReadAfterClose), strings.Contains(strings.ToLower(err.Error()), "request body too large"):
		writeError(writer, http.StatusRequestEntityTooLarge, "file_too_large", "单个文件不能超过 50 MiB")
	default:
		server.internalError(writer, "receive attachment", err)
	}
}
