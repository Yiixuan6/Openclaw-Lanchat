package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"lan-chat/internal/attachment"
	"lan-chat/internal/openclaw"
	"lan-chat/internal/store"
)

func (server *Server) handleListConversations(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversations, err := server.store.ListConversations(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "list conversations", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"conversations": conversations})
}

func (server *Server) handleCreateConversation(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	var input struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	conversation, err := server.store.CreateConversation(request.Context(), principal.UserID, input.Title, server.now())
	if errors.Is(err, store.ErrInvalidTitle) {
		writeError(writer, http.StatusBadRequest, "invalid_title", "对话标题应为 1 至 120 个字符")
		return
	}
	if err != nil {
		server.internalError(writer, "create conversation", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "conversation.create", Outcome: "success",
		ClientIP: clientIP(request), ResourceID: conversation.ID,
	})
	writeJSON(writer, http.StatusCreated, map[string]any{"conversation": conversation})
}

func (server *Server) handleRenameConversation(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	var input struct {
		Title string `json:"title"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	conversation, err := server.store.RenameConversation(request.Context(), principal.UserID, conversationID, input.Title, server.now())
	if errors.Is(err, store.ErrInvalidTitle) {
		writeError(writer, http.StatusBadRequest, "invalid_title", "对话标题应为 1 至 120 个字符")
		return
	}
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "rename conversation", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "conversation.rename", Outcome: "success",
		ClientIP: clientIP(request), ResourceID: conversation.ID,
	})
	writeJSON(writer, http.StatusOK, map[string]any{"conversation": conversation})
}

func (server *Server) handleDeleteConversation(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	if server.runs.active(runKey(principal.UserID, conversationID)) {
		writeError(writer, http.StatusConflict, "generation_active", "请先停止当前回复")
		return
	}
	attachments, err := server.store.ListAttachments(request.Context(), principal.UserID, conversationID)
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "list conversation attachments before delete", err)
		return
	}
	if err := server.store.DeleteConversation(request.Context(), principal.UserID, conversationID); errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	} else if err != nil {
		server.internalError(writer, "delete conversation", err)
		return
	}
	for _, attachmentRecord := range attachments {
		if err := server.attachments.Remove(attachmentRecord.RelativePath); err != nil {
			server.logger.Error("remove deleted conversation attachment failed", "attachment_id", attachmentRecord.ID, "error", err)
		}
	}
	if err := server.attachments.PruneConversationTree(principal.UserID, conversationID); err != nil {
		server.logger.Error("prune deleted conversation directories failed", "conversation_id", conversationID, "error", err)
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "conversation.delete", Outcome: "success",
		ClientIP: clientIP(request), ResourceID: conversationID,
	})
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) handleListMessages(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	messages, err := server.store.ListMessages(request.Context(), principal.UserID, conversationID)
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "list messages", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"messages": messages})
}

func (server *Server) handleSendMessage(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	var input struct {
		Content       string   `json:"content"`
		AttachmentIDs []string `json:"attachmentIds"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	if strings.TrimSpace(input.Content) == "" && len(input.AttachmentIDs) > 0 {
		input.Content = "请分析所附文件。"
	}
	attachmentRecords, err := server.store.UnattachedAttachmentsForTurn(request.Context(), principal.UserID, conversationID, input.AttachmentIDs)
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusBadRequest, "attachment_not_available", "文件不存在、已发送或不属于当前对话")
		return
	}
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "validate message attachments", err)
		return
	}
	var attachmentBytes int64
	for _, record := range attachmentRecords {
		if attachmentBytes > server.attachments.Limits().MaxMessageUploadBytes-record.SizeBytes {
			writeError(writer, http.StatusRequestEntityTooLarge, "message_attachments_too_large", "每条消息的附件总量不能超过 150 MiB")
			return
		}
		attachmentBytes += record.SizeBytes
	}
	preparedFiles := make([]openclaw.InputFile, 0, len(attachmentRecords))
	unreadableNames := make([]string, 0)
	for _, record := range attachmentRecords {
		prepared, prepareErr := server.attachments.PrepareForOpenClawContext(request.Context(),
			record.RelativePath, record.DisplayName, record.Extension,
			record.ProcessingMode, record.SizeBytes,
		)
		if errors.Is(prepareErr, attachment.ErrNotAIReadable) {
			unreadableNames = append(unreadableNames, record.DisplayName)
			continue
		}
		if prepareErr != nil {
			server.logger.Warn("attachment extraction failed", "attachment_id", record.ID, "error", prepareErr)
			writeError(writer, http.StatusUnprocessableEntity, "attachment_processing_failed", "文件内容解析失败；原文件仍已安全保存")
			return
		}
		preparedFiles = append(preparedFiles, openclaw.InputFile{
			Filename: prepared.Filename, MediaType: prepared.MediaType, Data: prepared.Data,
		})
	}
	gatewayInput := input.Content
	if len(unreadableNames) > 0 {
		gatewayInput += "\n\n[LAN Chat 文件状态]\n以下附件已安全保存，但当前格式或大小不支持 AI 读取：" + strings.Join(unreadableNames, "、") + "。请明确告知用户你没有读取这些文件的内容，不得推测其内容。"
	}
	key := runKey(principal.UserID, conversationID)
	runContext, started := server.runs.start(request.Context(), key)
	if !started {
		writeError(writer, http.StatusConflict, "generation_active", "当前对话正在生成回复")
		return
	}
	defer server.runs.finish(key)

	now := server.now()
	userMessage, assistantMessage, conversation, err := server.store.CreateTurnWithAttachments(runContext, principal.UserID, conversationID, input.Content, input.AttachmentIDs, now)
	if errors.Is(err, store.ErrInvalidMessage) {
		writeError(writer, http.StatusBadRequest, "invalid_message", "消息不能为空且不能超过 64 KiB")
		return
	}
	if errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	}
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(writer, http.StatusBadRequest, "attachment_not_available", "文件不存在、已发送或不属于当前对话")
		return
	}
	if err != nil {
		server.internalError(writer, "create message turn", err)
		return
	}
	historyRecords, err := server.store.CompletedHistoryBefore(runContext, principal.UserID, conversationID, userMessage.ID)
	if err != nil {
		server.finishAssistant(principal.UserID, conversationID, assistantMessage.ID, "", "", "failed")
		server.internalError(writer, "load authoritative conversation history", err)
		return
	}
	replayHistory := make([]openclaw.HistoryMessage, 0, len(historyRecords))
	for _, message := range historyRecords {
		replayHistory = append(replayHistory, openclaw.HistoryMessage{Role: message.Role, Content: message.Content})
	}

	flusher, ok := writer.(http.Flusher)
	if !ok {
		server.finishAssistant(principal.UserID, conversationID, assistantMessage.ID, "", "", "failed")
		writeError(writer, http.StatusInternalServerError, "streaming_unavailable", "服务器不支持流式响应")
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-cache, no-transform")
	writer.Header().Set("Connection", "keep-alive")
	writer.WriteHeader(http.StatusOK)
	if err := writeSSE(writer, "turn.created", map[string]any{"userMessage": userMessage, "assistantMessage": assistantMessage}); err != nil {
		server.finishAssistant(principal.UserID, conversationID, assistantMessage.ID, "", "", "cancelled")
		return
	}
	flusher.Flush()
	runDirectory, outputsDirectory, artifactGrantPath, err := server.createChatExchange(assistantMessage.ID)
	if err != nil {
		server.finishAssistant(principal.UserID, conversationID, assistantMessage.ID, "", "", "failed")
		server.logger.Error("create chat output exchange failed", "conversation_id", conversationID, "error", err)
		_ = writeSSE(writer, "stream.error", map[string]string{"code": "output_exchange_failed", "message": "无法准备 AI 文件输出目录，请稍后重试"})
		_ = writeSSE(writer, "done", map[string]string{"status": "failed"})
		flusher.Flush()
		return
	}
	defer func() {
		if err := server.removeChatExchange(runDirectory); err != nil {
			server.logger.Warn("remove chat output exchange failed", "conversation_id", conversationID, "error", err)
		}
	}()

	server.audit(context.WithoutCancel(request.Context()), store.AuditEvent{
		OccurredAt: now, ActorUserID: principal.UserID,
		EventType: "message.send", Outcome: "success",
		ClientIP: clientIP(request), ResourceID: conversationID,
	})

	var assembled strings.Builder
	var completedParts strings.Builder
	var authoritativeText string
	var responseID string
	instructions := chatOutputInstructions(outputsDirectory, filepath.Base(runDirectory))
	if server.memory != nil {
		memoryInstructions, memoryErr := server.memory.Instructions(runContext, principal.UserID)
		if memoryErr != nil {
			server.logger.Warn("load account memory for chat failed", "user_id", principal.UserID, "error", memoryErr)
		} else {
			instructions += "\n\n" + memoryInstructions
		}
	}
	streamErr := server.gateway.Stream(runContext, openclaw.StreamRequest{
		AgentID:      conversation.AgentID,
		SessionKey:   chatTurnSessionKey(conversation.OpenClawSessionKey, assistantMessage.ID),
		Input:        gatewayInput,
		Instructions: instructions,
		Files:        preparedFiles,
		History:      replayHistory,
	}, func(event openclaw.Event) error {
		switch event.Kind {
		case openclaw.EventCreated:
			responseID = event.ResponseID
			if err := writeSSE(writer, "response.created", map[string]string{"messageId": assistantMessage.ID}); err != nil {
				return err
			}
		case openclaw.EventTextDelta:
			assembled.WriteString(event.Text)
			if assembled.Len() > store.MaxMessageBytes*4 {
				return errors.New("assistant response exceeds storage limit")
			}
			if err := writeSSE(writer, "text.delta", map[string]string{"delta": event.Text}); err != nil {
				return err
			}
		case openclaw.EventTextDone:
			if completedParts.Len()+len(event.Text) > store.MaxMessageBytes*4 {
				return errors.New("assistant response exceeds storage limit")
			}
			completedParts.WriteString(event.Text)
		case openclaw.EventCompleted:
			if event.ResponseID != "" {
				responseID = event.ResponseID
			}
			if event.Text != "" {
				if len(event.Text) > store.MaxMessageBytes*4 {
					return errors.New("assistant response exceeds storage limit")
				}
				authoritativeText = event.Text
			} else if completedParts.Len() > 0 {
				authoritativeText = completedParts.String()
			}
		case openclaw.EventDone:
			return nil
		}
		flusher.Flush()
		return nil
	})

	finalText := assembled.String()
	if authoritativeText != "" {
		finalText = authoritativeText
	}
	finalText = sanitizeArtifactReferences(finalText)
	status := "completed"
	errorCode := ""
	if streamErr != nil {
		status, errorCode = classifyStreamError(streamErr, runContext)
	}
	server.finishAssistant(principal.UserID, conversationID, assistantMessage.ID, finalText, responseID, status)
	if status == "completed" && server.memory != nil {
		memoryContext, cancelMemory := context.WithTimeout(context.Background(), 5*time.Second)
		if err := server.memory.RecordCompletedTurn(memoryContext, principal.UserID, input.Content); err != nil {
			server.logger.Warn("queue account memory update failed", "user_id", principal.UserID, "error", err)
		}
		cancelMemory()
	}
	generatedAttachments := []store.Attachment{}
	if streamErr == nil {
		importContext, cancelImport := context.WithTimeout(context.Background(), 5*time.Minute)
		generatedAttachments, err = server.importChatOutputs(importContext, principal.UserID, conversationID, assistantMessage.ID, outputsDirectory)
		cancelImport()
		if err != nil {
			server.logger.Error("import chat outputs failed", "conversation_id", conversationID, "error", err)
			server.audit(context.WithoutCancel(request.Context()), store.AuditEvent{
				OccurredAt: server.now(), ActorUserID: principal.UserID,
				EventType: "chat.output.import", Outcome: "failure",
				ClientIP: clientIP(request), ResourceID: conversationID, ErrorCode: classifyChatOutputError(err),
			})
			_ = writeSSE(writer, "output.warning", map[string]string{"message": chatOutputErrorMessage(err)})
		} else if len(generatedAttachments) > 0 {
			server.audit(context.WithoutCancel(request.Context()), store.AuditEvent{
				OccurredAt: server.now(), ActorUserID: principal.UserID,
				EventType: "chat.output.import", Outcome: "success",
				ClientIP: clientIP(request), ResourceID: conversationID,
			})
		} else if artifactGrantWasUsed(artifactGrantPath) {
			_ = writeSSE(writer, "output.warning", map[string]string{"message": "AI 调用了文件生成工具，但没有产生可导入的文件，请重试"})
		} else if containsArtifactReference(finalText) {
			server.logger.Warn("assistant reported artifact outside the current turn output", "conversation_id", conversationID, "message_id", assistantMessage.ID)
			_ = writeSSE(writer, "output.warning", map[string]string{"message": "AI 未将文件保存到当前对话的安全输出目录，因此无法下载；请重新生成"})
		}
	}
	if streamErr != nil {
		server.audit(context.WithoutCancel(request.Context()), store.AuditEvent{
			OccurredAt: server.now(), ActorUserID: principal.UserID,
			EventType: "openclaw.request", Outcome: "failure",
			ClientIP: clientIP(request), ResourceID: conversationID, ErrorCode: errorCode,
		})
		_ = writeSSE(writer, "stream.error", map[string]string{"code": errorCode, "message": streamErrorMessage(errorCode)})
	} else {
		server.audit(context.WithoutCancel(request.Context()), store.AuditEvent{
			OccurredAt: server.now(), ActorUserID: principal.UserID,
			EventType: "openclaw.request", Outcome: "success",
			ClientIP: clientIP(request), ResourceID: conversationID,
		})
		_ = writeSSE(writer, "response.completed", map[string]any{
			"message": store.Message{
				ID: assistantMessage.ID, ConversationID: conversationID,
				Role: "assistant", Content: finalText, Status: "completed",
				CreatedAt: assistantMessage.CreatedAt, Attachments: generatedAttachments,
			},
		})
	}
	_ = writeSSE(writer, "done", map[string]string{"status": status})
	flusher.Flush()
}

func (server *Server) handleStopGeneration(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	conversationID := request.PathValue("conversationID")
	if _, err := server.store.ConversationForUser(request.Context(), principal.UserID, conversationID); errors.Is(err, store.ErrConversationNotFound) {
		writeError(writer, http.StatusNotFound, "conversation_not_found", "对话不存在")
		return
	} else if err != nil {
		server.internalError(writer, "find conversation for stop", err)
		return
	}
	stopped := server.runs.stop(runKey(principal.UserID, conversationID))
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID,
		EventType: "generation.stop", Outcome: "success",
		ClientIP: clientIP(request), ResourceID: conversationID,
	})
	writeJSON(writer, http.StatusOK, map[string]bool{"stopped": stopped})
}

func (server *Server) finishAssistant(userID, conversationID, messageID, content, responseID, status string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.store.FinishAssistantMessage(ctx, userID, conversationID, messageID, content, responseID, status, server.now()); err != nil {
		server.logger.Error("persist assistant response failed", "conversation_id", conversationID, "status", status, "error", err)
	}
}

func (server *Server) internalError(writer http.ResponseWriter, operation string, err error) {
	server.logger.Error("API operation failed", "operation", operation, "error", err)
	writeError(writer, http.StatusInternalServerError, "internal_error", "服务暂时不可用")
}

func runKey(userID, conversationID string) string {
	return userID + "\x00" + conversationID
}

func chatTurnSessionKey(base, assistantMessageID string) string {
	suffix := ":turn:" + assistantMessageID
	if len(base)+len(suffix) <= 200 {
		return base + suffix
	}
	maximumBase := 200 - len(suffix)
	if maximumBase < len("lan-chat:") {
		return "lan-chat:" + assistantMessageID
	}
	return strings.TrimRight(base[:maximumBase], ":-_") + suffix
}

func writeSSE(writer http.ResponseWriter, event string, data any) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("encode SSE event: %w", err)
	}
	if _, err := fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event, encoded); err != nil {
		return fmt.Errorf("write SSE event: %w", err)
	}
	return nil
}

func classifyStreamError(err error, ctx context.Context) (string, string) {
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return "cancelled", "generation_cancelled"
	}
	var statusError *openclaw.HTTPStatusError
	if errors.As(err, &statusError) && statusError.StatusCode >= 500 {
		return "failed", "gateway_unavailable"
	}
	return "failed", "gateway_error"
}

func streamErrorMessage(code string) string {
	if code == "generation_cancelled" {
		return "回复已停止"
	}
	if code == "gateway_unavailable" {
		return "AI 暂时不可用，请稍后重试"
	}
	return "生成回复失败，请稍后重试"
}
