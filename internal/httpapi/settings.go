package httpapi

import (
	"errors"
	"net/http"

	"lan-chat/internal/memory"
	"lan-chat/internal/store"
)

func (server *Server) handleGetProfile(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	user, err := server.store.UserByID(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "get profile", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"user": publicUser(user)})
}

func (server *Server) handleUpdateProfile(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	var input struct {
		Nickname string `json:"nickname"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	nickname, err := store.NormalizeNickname(input.Nickname)
	if errors.Is(err, store.ErrInvalidNickname) {
		writeError(writer, http.StatusBadRequest, "invalid_nickname", "昵称必须为 1 至 32 个字符且不能包含控制字符")
		return
	}
	if err != nil {
		server.internalError(writer, "validate profile nickname", err)
		return
	}
	if err := server.store.SetUserNickname(request.Context(), principal.UserID, nickname, server.now()); err != nil {
		server.internalError(writer, "update profile nickname", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "profile.nickname.update",
		Outcome: "success", ClientIP: clientIP(request), ResourceID: principal.UserID,
		Details: "username=" + principal.Username,
	})
	user, err := server.store.UserByID(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "read updated profile", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"user": publicUser(user)})
}

func (server *Server) handleGetMemory(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	snapshot, err := server.memory.Snapshot(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "get account memory", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"memory": snapshot})
}

func (server *Server) handleSaveMemory(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	var input struct {
		Content         string `json:"content"`
		ExpectedVersion int64  `json:"expectedVersion"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	snapshot, err := server.memory.Save(request.Context(), principal.UserID, input.Content, input.ExpectedVersion)
	if server.writeMemoryError(writer, err) {
		return
	}
	server.auditMemory(request, principal, "memory.save", "")
	writeJSON(writer, http.StatusOK, map[string]any{"memory": snapshot})
}

func (server *Server) handleClearMemory(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	var input struct {
		ExpectedVersion int64 `json:"expectedVersion"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	snapshot, err := server.memory.Clear(request.Context(), principal.UserID, input.ExpectedVersion)
	if server.writeMemoryError(writer, err) {
		return
	}
	server.auditMemory(request, principal, "memory.clear", "")
	writeJSON(writer, http.StatusOK, map[string]any{"memory": snapshot})
}

func (server *Server) handleSetMemoryAuto(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	snapshot, err := server.memory.SetAutoEnabled(request.Context(), principal.UserID, input.Enabled)
	if server.writeMemoryError(writer, err) {
		return
	}
	server.auditMemory(request, principal, "memory.auto.update", "")
	writeJSON(writer, http.StatusOK, map[string]any{"memory": snapshot})
}

func (server *Server) handleGenerateMemory(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	if err := server.memory.RequestGeneration(request.Context(), principal.UserID); err != nil {
		server.internalError(writer, "request account memory generation", err)
		return
	}
	server.auditMemory(request, principal, "memory.generate.request", "")
	writeJSON(writer, http.StatusAccepted, map[string]string{"status": "queued"})
}

func (server *Server) handleListMemoryRevisions(writer http.ResponseWriter, _ *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	revisions, err := server.memory.Revisions(principal.UserID)
	if err != nil {
		server.internalError(writer, "list account memory revisions", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"revisions": revisions})
}

func (server *Server) handleRestoreMemoryRevision(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	if !server.requireMemorySettings(writer) {
		return
	}
	var input struct {
		ExpectedVersion int64 `json:"expectedVersion"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	revisionID := request.PathValue("revisionID")
	snapshot, err := server.memory.Restore(request.Context(), principal.UserID, revisionID, input.ExpectedVersion)
	if server.writeMemoryError(writer, err) {
		return
	}
	server.auditMemory(request, principal, "memory.revision.restore", revisionID)
	writeJSON(writer, http.StatusOK, map[string]any{"memory": snapshot})
}

func (server *Server) requireMemorySettings(writer http.ResponseWriter) bool {
	if server.memory == nil {
		writeError(writer, http.StatusServiceUnavailable, "memory_unavailable", "个人记忆服务暂不可用")
		return false
	}
	return true
}

func (server *Server) writeMemoryError(writer http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case errors.Is(err, store.ErrMemoryVersionConflict):
		writeError(writer, http.StatusConflict, "memory_version_conflict", "个人记忆已在其他页面更新，请重新加载后再试")
	case errors.Is(err, memory.ErrInvalidContent):
		writeError(writer, http.StatusBadRequest, "invalid_memory", "个人记忆必须是 8 KiB 以内的有效 Markdown")
	case errors.Is(err, memory.ErrSensitiveContent):
		writeError(writer, http.StatusBadRequest, "sensitive_memory", "个人记忆不能保存密码、令牌、验证码或密钥等敏感信息")
	default:
		server.logger.Error("account memory settings operation failed", "error", err)
		writeError(writer, http.StatusInternalServerError, "memory_operation_failed", "个人记忆操作失败，请稍后重试")
	}
	return true
}

func (server *Server) auditMemory(request *http.Request, principal store.Principal, eventType, details string) {
	server.audit(request.Context(), store.AuditEvent{
		OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: eventType,
		Outcome: "success", ClientIP: clientIP(request), ResourceID: principal.UserID, Details: details,
	})
}
