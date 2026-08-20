package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"lan-chat/internal/attachment"
	"lan-chat/internal/store"
)

func (server *Server) handleListTasks(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	tasks, err := server.store.ListTasks(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "list tasks", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"tasks": tasks})
}

func (server *Server) handleCreateTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	var input struct {
		Title  string `json:"title"`
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	task, err := server.store.CreateTask(request.Context(), principal.UserID, input.Title, input.Prompt, "", server.now())
	if errors.Is(err, store.ErrTaskInvalid) {
		writeError(writer, http.StatusBadRequest, "invalid_task", "任务标题和要求不能为空，且不能超过长度限制")
		return
	}
	if err != nil {
		server.internalError(writer, "create task", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.create", Outcome: "success", ClientIP: clientIP(request), ResourceID: task.ID})
	writeJSON(writer, http.StatusCreated, map[string]any{"task": task})
}

func (server *Server) handleGetTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	server.writeTaskDetail(writer, request, principal, request.PathValue("taskID"))
}

func (server *Server) writeTaskDetail(writer http.ResponseWriter, request *http.Request, principal store.Principal, taskID string) {
	task, err := server.store.TaskForUser(request.Context(), principal.UserID, taskID)
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "get task", err)
		return
	}
	inputs, err := server.store.ListTaskInputs(request.Context(), principal.UserID, taskID)
	if err != nil {
		server.internalError(writer, "list task inputs", err)
		return
	}
	outputs, err := server.store.ListTaskOutputs(request.Context(), principal.UserID, taskID)
	if err != nil {
		server.internalError(writer, "list task outputs", err)
		return
	}
	attempts, err := server.store.ListTaskAttempts(request.Context(), principal.UserID, taskID)
	if err != nil {
		server.internalError(writer, "list task attempts", err)
		return
	}
	writeJSON(writer, http.StatusOK, map[string]any{"task": task, "inputs": inputs, "outputs": outputs, "attempts": attempts})
}

func (server *Server) handleUploadTaskInput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	taskID := request.PathValue("taskID")
	task, err := server.store.TaskForUser(request.Context(), principal.UserID, taskID)
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find task for upload", err)
		return
	}
	if task.Status != "draft" {
		writeError(writer, http.StatusConflict, "task_not_draft", "只有草稿任务可以添加文件")
		return
	}

	limits := server.attachments.Limits()
	request.Body = http.MaxBytesReader(writer, request.Body, limits.MaxUploadBytes+multipartOverheadAllowance)
	reader, err := request.MultipartReader()
	if err != nil {
		writeError(writer, http.StatusUnsupportedMediaType, "multipart_required", "上传必须使用 multipart/form-data")
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		writeError(writer, http.StatusBadRequest, "file_required", "请选择一个文件")
		return
	}
	defer part.Close()

	server.uploadMu.Lock()
	defer server.uploadMu.Unlock()
	usage, err := server.store.UserStorageBytes(request.Context(), principal.UserID)
	if err != nil {
		server.internalError(writer, "read task file quota", err)
		return
	}
	saved, err := server.attachments.SaveTaskInput(request.Context(), principal.UserID, taskID, part.FileName(), part, usage)
	if err != nil {
		if errors.Is(err, attachment.ErrUnsupportedType) {
			writeError(writer, http.StatusUnsupportedMediaType, "unsupported_file_type", "任务输入文件类型不受支持，请查看上传界面的支持列表")
			return
		}
		server.writeAttachmentError(writer, err)
		return
	}
	// Browsers disagree on MIME values for source code, HEIC and HEIF. Task
	// inputs are therefore accepted based on the server-side extension/content
	// validation performed by SaveTaskInput, not the untrusted multipart MIME.
	if extra, extraErr := reader.NextPart(); extraErr == nil || (extra != nil && !errors.Is(extraErr, io.EOF)) {
		_ = server.attachments.RemoveTaskFile(saved.RelativePath)
		writeError(writer, http.StatusBadRequest, "single_file_required", "每次只能上传一个文件")
		return
	}
	record, err := server.store.AddTaskInput(request.Context(), store.TaskInput{ID: saved.ID, UserID: principal.UserID, TaskID: taskID,
		DisplayName: saved.DisplayName, Extension: saved.Extension, MediaType: saved.MediaType, SizeBytes: saved.SizeBytes,
		SHA256: saved.SHA256, RelativePath: saved.RelativePath, ProcessingMode: saved.ProcessingMode, Warning: saved.Warning, CreatedAt: server.now()})
	if err != nil {
		_ = server.attachments.RemoveTaskFile(saved.RelativePath)
		if errors.Is(err, store.ErrTaskInputLimit) {
			writeError(writer, http.StatusRequestEntityTooLarge, "task_input_limit", "每个任务的全部输入文件合计不能超过 100 MiB")
			return
		}
		if errors.Is(err, store.ErrTaskStateConflict) {
			writeError(writer, http.StatusConflict, "task_not_draft", "任务开始后不能添加输入文件")
			return
		}
		server.internalError(writer, "persist task input", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.input.upload", Outcome: "success", ClientIP: clientIP(request), ResourceID: taskID, Details: fmt.Sprintf("input=%s size=%d", record.ID, record.SizeBytes)})
	writeJSON(writer, http.StatusCreated, map[string]any{"input": record})
}

func (server *Server) handleDeleteTaskInput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	value, err := server.store.DeleteTaskInput(request.Context(), principal.UserID, request.PathValue("taskID"), request.PathValue("inputID"))
	if errors.Is(err, store.ErrTaskInputNotFound) || errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_input_not_found", "任务文件不存在")
		return
	}
	if errors.Is(err, store.ErrTaskStateConflict) {
		writeError(writer, http.StatusConflict, "task_not_draft", "任务开始后不能删除输入文件")
		return
	}
	if err != nil {
		server.internalError(writer, "delete task input", err)
		return
	}
	if err := server.attachments.RemoveTaskFile(value.RelativePath); err != nil {
		server.logger.Error("remove task input failed", "input_id", value.ID, "error", err)
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.input.delete", Outcome: "success", ClientIP: clientIP(request), ResourceID: value.ID})
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) handleStartTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	task, err := server.store.QueueTask(request.Context(), principal.UserID, request.PathValue("taskID"), server.now())
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if errors.Is(err, store.ErrTaskStateConflict) {
		writeError(writer, http.StatusConflict, "task_state_conflict", "当前任务状态不能开始")
		return
	}
	if err != nil {
		server.internalError(writer, "queue task", err)
		return
	}
	server.tasks.Wake()
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.start", Outcome: "success", ClientIP: clientIP(request), ResourceID: task.ID})
	writeJSON(writer, http.StatusOK, map[string]any{"task": task})
}

func (server *Server) handleStopTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	taskID := request.PathValue("taskID")
	task, err := server.store.CancelTask(request.Context(), principal.UserID, taskID, server.now())
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if errors.Is(err, store.ErrTaskStateConflict) {
		writeError(writer, http.StatusConflict, "task_state_conflict", "当前任务不能停止")
		return
	}
	if err != nil {
		server.internalError(writer, "cancel task", err)
		return
	}
	server.tasks.Cancel(taskID)
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.stop", Outcome: "success", ClientIP: clientIP(request), ResourceID: task.ID})
	writeJSON(writer, http.StatusOK, map[string]any{"task": task})
}

func (server *Server) handleRetryTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	original, err := server.store.TaskForUser(request.Context(), principal.UserID, request.PathValue("taskID"))
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find task for retry", err)
		return
	}
	if original.Status == "draft" || original.Status == "queued" || original.Status == "running" {
		writeError(writer, http.StatusConflict, "task_state_conflict", "任务结束后才能重试")
		return
	}
	task, err := server.store.CreateTask(request.Context(), principal.UserID, original.Title+"（重试）", original.Prompt, original.ID, server.now())
	if err != nil {
		server.internalError(writer, "retry task", err)
		return
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.retry", Outcome: "success", ClientIP: clientIP(request), ResourceID: task.ID, Details: "source=" + original.ID})
	writeJSON(writer, http.StatusCreated, map[string]any{"task": task, "requiresInputUpload": true})
}

func (server *Server) handleContinueTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	var input struct {
		Prompt string `json:"prompt"`
	}
	if err := decodeJSON(writer, request, &input); err != nil {
		return
	}
	task, err := server.store.ContinueTask(request.Context(), principal.UserID, request.PathValue("taskID"), input.Prompt, server.now())
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if errors.Is(err, store.ErrTaskInvalid) {
		writeError(writer, http.StatusBadRequest, "invalid_task_continuation", "补充要求不能为空，且不能超过长度限制")
		return
	}
	if errors.Is(err, store.ErrTaskStateConflict) {
		writeError(writer, http.StatusConflict, "task_state_conflict", "请等待当前任务结束后再继续")
		return
	}
	if err != nil {
		server.internalError(writer, "continue task", err)
		return
	}
	server.tasks.Wake()
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.continue", Outcome: "success", ClientIP: clientIP(request), ResourceID: task.ID, Details: fmt.Sprintf("attempt=%d", task.AttemptCount)})
	writeJSON(writer, http.StatusOK, map[string]any{"task": task})
}

func (server *Server) handleDeleteTask(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	taskID := request.PathValue("taskID")
	_, err := server.store.DeleteTask(request.Context(), principal.UserID, taskID)
	if errors.Is(err, store.ErrTaskNotFound) {
		writeError(writer, http.StatusNotFound, "task_not_found", "任务不存在")
		return
	}
	if errors.Is(err, store.ErrTaskStateConflict) {
		writeError(writer, http.StatusConflict, "task_running", "请先停止正在运行的任务")
		return
	}
	if err != nil {
		server.internalError(writer, "delete task", err)
		return
	}
	if err := server.attachments.RemoveTaskTree(principal.UserID, taskID); err != nil {
		server.logger.Error("remove task tree failed", "task_id", taskID, "error", err)
	}
	if err := server.tasks.RemoveExchange(taskID); err != nil {
		server.logger.Error("remove task exchange failed", "task_id", taskID, "error", err)
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.delete", Outcome: "success", ClientIP: clientIP(request), ResourceID: taskID})
	writer.WriteHeader(http.StatusNoContent)
}

func (server *Server) handleDownloadTaskOutput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	record, err := server.store.TaskOutputForUser(request.Context(), principal.UserID, request.PathValue("taskID"), request.PathValue("outputID"))
	if errors.Is(err, store.ErrTaskOutputNotFound) {
		writeError(writer, http.StatusNotFound, "task_output_not_found", "生成文件不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "find task output", err)
		return
	}
	file, err := server.attachments.Open(record.RelativePath)
	if err != nil {
		server.internalError(writer, "open task output", err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != record.SizeBytes {
		server.internalError(writer, "validate task output", errors.New("task output metadata mismatch"))
		return
	}
	writer.Header().Set("Content-Type", record.MediaType)
	writer.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": record.DisplayName}))
	writer.Header().Set("Accept-Ranges", "bytes")
	http.ServeContent(writer, request, record.DisplayName, info.ModTime(), file)
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.output.download", Outcome: "success", ClientIP: clientIP(request), ResourceID: record.ID, Details: fmt.Sprintf("size=%d", record.SizeBytes)})
}

func (server *Server) handleDeleteTaskOutput(writer http.ResponseWriter, request *http.Request, principal store.Principal, _ string) {
	record, err := server.store.DeleteTaskOutput(request.Context(), principal.UserID, request.PathValue("taskID"), request.PathValue("outputID"))
	if errors.Is(err, store.ErrTaskOutputNotFound) {
		writeError(writer, http.StatusNotFound, "task_output_not_found", "生成文件不存在")
		return
	}
	if err != nil {
		server.internalError(writer, "delete task output", err)
		return
	}
	if err := server.attachments.RemoveTaskFile(record.RelativePath); err != nil {
		server.logger.Error("remove task output failed", "output_id", record.ID, "error", err)
	}
	server.audit(request.Context(), store.AuditEvent{OccurredAt: server.now(), ActorUserID: principal.UserID, EventType: "task.output.delete", Outcome: "success", ClientIP: clientIP(request), ResourceID: record.ID})
	writer.WriteHeader(http.StatusNoContent)
}
