package httpapi

import (
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"lan-chat/internal/store"
)

var previewImageMediaTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
	"image/heic": true,
	"image/heif": true,
}

func previewableImage(mediaType string) bool {
	mediaType = strings.ToLower(strings.TrimSpace(strings.Split(mediaType, ";")[0]))
	return previewImageMediaTypes[mediaType]
}

func (server *Server) serveImagePreview(writer http.ResponseWriter, request *http.Request, principal store.Principal, displayName, mediaType, relativePath string, sizeBytes int64, eventType, resourceID string) {
	if !previewableImage(mediaType) {
		writeError(writer, http.StatusUnsupportedMediaType, "image_preview_unsupported", "该文件不是可预览的图片")
		return
	}
	file, err := server.attachments.Open(relativePath)
	if err != nil {
		server.internalError(writer, "open image preview", err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != sizeBytes {
		server.internalError(writer, "validate image preview", errors.New("image preview metadata mismatch"))
		return
	}
	writer.Header().Set("Content-Type", mediaType)
	writer.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": displayName}))
	writer.Header().Set("Accept-Ranges", "bytes")
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	writer.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	writer.Header().Set("X-Frame-Options", "DENY")
	http.ServeContent(writer, request, displayName, info.ModTime(), file)
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: eventType, Outcome: "success", ClientIP: clientIP(request),
		ResourceID: resourceID, Details: fmt.Sprintf("size=%d", sizeBytes),
	})
}

func (server *Server) handlePreviewAttachment(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	record, err := server.store.AttachmentForUser(request.Context(), principal.UserID, request.PathValue("conversationID"), request.PathValue("attachmentID"))
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusNotFound, "attachment_not_found", "图片不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find attachment preview", err)
		return
	}
	server.serveImagePreview(writer, request, principal, record.DisplayName, record.MediaType, record.RelativePath, record.SizeBytes, "attachment.preview", record.ID)
}

func (server *Server) handlePreviewTaskInput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	record, err := server.store.TaskInputForUser(request.Context(), principal.UserID, request.PathValue("taskID"), request.PathValue("inputID"))
	if errors.Is(err, store.ErrTaskInputNotFound) || errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_input_not_found", "任务图片不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find task input preview", err)
		return
	}
	server.serveImagePreview(writer, request, principal, record.DisplayName, record.MediaType, record.RelativePath, record.SizeBytes, "task.input.preview", record.ID)
}

func (server *Server) handlePreviewTaskOutput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	record, err := server.store.TaskOutputForUser(request.Context(), principal.UserID, request.PathValue("taskID"), request.PathValue("outputID"))
	if errors.Is(err, store.ErrTaskOutputNotFound) || errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_output_not_found", "生成图片不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find task output preview", err)
		return
	}
	server.serveImagePreview(writer, request, principal, record.DisplayName, record.MediaType, record.RelativePath, record.SizeBytes, "task.output.preview", record.ID)
}
