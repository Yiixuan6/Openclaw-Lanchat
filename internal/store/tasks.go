package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	MaxTaskTitleBytes  = 160
	MaxTaskPromptBytes = 64 * 1024
	MaxTaskInputBytes  = 100 * 1024 * 1024
)

var (
	ErrTaskNotFound       = errors.New("task not found")
	ErrTaskInvalid        = errors.New("invalid task")
	ErrTaskStateConflict  = errors.New("task state conflict")
	ErrTaskInputNotFound  = errors.New("task input not found")
	ErrTaskOutputNotFound = errors.New("task output not found")
	ErrTaskInputLimit     = errors.New("task input limit reached")
)

type Task struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Prompt        string     `json:"prompt"`
	Status        string     `json:"status"`
	Progress      string     `json:"progress,omitempty"`
	ResultText    string     `json:"resultText,omitempty"`
	ErrorCode     string     `json:"errorCode,omitempty"`
	ErrorMessage  string     `json:"errorMessage,omitempty"`
	RetryOfTaskID string     `json:"retryOfTaskId,omitempty"`
	AttemptCount  int        `json:"attemptCount"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	QueuedAt      *time.Time `json:"queuedAt,omitempty"`
	StartedAt     *time.Time `json:"startedAt,omitempty"`
	FinishedAt    *time.Time `json:"finishedAt,omitempty"`
	UserID        string     `json:"-"`
	SessionKey    string     `json:"-"`
	AgentID       string     `json:"-"`
	RunPrompt     string     `json:"-"`
}

type TaskAttempt struct {
	ID           string    `json:"id"`
	TaskID       string    `json:"taskId"`
	Sequence     int       `json:"sequence"`
	Prompt       string    `json:"prompt"`
	Status       string    `json:"status"`
	ResultText   string    `json:"resultText,omitempty"`
	ErrorCode    string    `json:"errorCode,omitempty"`
	ErrorMessage string    `json:"errorMessage,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	FinishedAt   time.Time `json:"finishedAt"`
	UserID       string    `json:"-"`
}

type TaskInput struct {
	ID             string    `json:"id"`
	TaskID         string    `json:"taskId"`
	DisplayName    string    `json:"name"`
	Extension      string    `json:"extension"`
	MediaType      string    `json:"mediaType"`
	SizeBytes      int64     `json:"sizeBytes"`
	SHA256         string    `json:"sha256"`
	ProcessingMode string    `json:"processingMode"`
	Warning        string    `json:"warning,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	RelativePath   string    `json:"-"`
	UserID         string    `json:"-"`
}

type TaskOutput struct {
	ID           string    `json:"id"`
	TaskID       string    `json:"taskId"`
	DisplayName  string    `json:"name"`
	Extension    string    `json:"extension"`
	MediaType    string    `json:"mediaType"`
	SizeBytes    int64     `json:"sizeBytes"`
	SHA256       string    `json:"sha256"`
	CreatedAt    time.Time `json:"createdAt"`
	RelativePath string    `json:"-"`
	UserID       string    `json:"-"`
}

type TaskFiles struct {
	Inputs  []TaskInput
	Outputs []TaskOutput
}

func (s *Store) CreateTask(ctx context.Context, userID, title, prompt, retryOf string, now time.Time) (Task, error) {
	title = strings.TrimSpace(title)
	prompt = strings.TrimSpace(prompt)
	if title == "" || prompt == "" || len([]byte(title)) > MaxTaskTitleBytes || len([]byte(prompt)) > MaxTaskPromptBytes {
		return Task{}, ErrTaskInvalid
	}
	id, err := newID("tsk")
	if err != nil {
		return Task{}, err
	}
	sessionKey := "lan-chat:" + userID + ":task:" + id
	stamp := now.UTC().UnixMilli()
	var retryValue any
	if retryOf != "" {
		if _, err := s.TaskForUser(ctx, userID, retryOf); err != nil {
			return Task{}, err
		}
		retryValue = retryOf
	}
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO tasks (id, user_id, title, prompt, status, openclaw_session_key, agent_id, retry_of_task_id, created_at, updated_at)
		SELECT ?, u.id, ?, ?, 'draft', ?,
		       CASE u.department
		         WHEN 'technology' THEN 'lan-technology'
		         WHEN 'business' THEN 'lan-business'
		         ELSE 'lan-assistant'
		       END,
		       ?, ?, ?
		FROM users u WHERE u.id = ? AND u.disabled = 0`,
		id, title, prompt, sessionKey, retryValue, stamp, stamp, userID)
	if err != nil {
		return Task{}, fmt.Errorf("create task: %w", err)
	}
	affected, _ := result.RowsAffected()
	if affected != 1 {
		return Task{}, ErrTaskInvalid
	}
	return s.TaskForUser(ctx, userID, id)
}

func (s *Store) TaskForUser(ctx context.Context, userID, taskID string) (Task, error) {
	row := s.db.QueryRowContext(ctx, taskSelect+" WHERE id = ? AND user_id = ?", taskID, userID)
	task, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("get task: %w", err)
	}
	return task, nil
}

func (s *Store) ListTasks(ctx context.Context, userID string) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, taskSelect+" WHERE user_id = ? ORDER BY updated_at DESC, id DESC", userID)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer rows.Close()
	result := make([]Task, 0)
	for rows.Next() {
		task, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("scan task: %w", err)
		}
		result = append(result, task)
	}
	return result, rows.Err()
}

func (s *Store) QueueTask(ctx context.Context, userID, taskID string, now time.Time) (Task, error) {
	stamp := now.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET status = 'queued', progress = 'Waiting', queued_at = ?, updated_at = ?,
		       error_code = '', error_message = '', result_text = '', finished_at = NULL,
		       run_prompt = prompt, attempt_count = attempt_count + 1
		WHERE id = ? AND user_id = ? AND status = 'draft'`, stamp, stamp, taskID, userID)
	if err != nil {
		return Task{}, fmt.Errorf("queue task: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
			return Task{}, err
		}
		return Task{}, ErrTaskStateConflict
	}
	return s.TaskForUser(ctx, userID, taskID)
}

func (s *Store) ContinueTask(ctx context.Context, userID, taskID, prompt string, now time.Time) (Task, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" || len([]byte(prompt)) > MaxTaskPromptBytes {
		return Task{}, ErrTaskInvalid
	}
	stamp := now.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET status = 'queued', progress = 'Waiting', queued_at = ?, updated_at = ?,
		       error_code = '', error_message = '', result_text = '', finished_at = NULL,
		       run_prompt = ?, attempt_count = attempt_count + 1
		WHERE id = ? AND user_id = ?
		  AND status IN ('completed', 'failed', 'cancelled', 'interrupted')`, stamp, stamp, prompt, taskID, userID)
	if err != nil {
		return Task{}, fmt.Errorf("continue task: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
			return Task{}, err
		}
		return Task{}, ErrTaskStateConflict
	}
	return s.TaskForUser(ctx, userID, taskID)
}

func (s *Store) ClaimNextTask(ctx context.Context, now time.Time) (Task, error) {
	stamp := now.UTC().UnixMilli()
	row := s.db.QueryRowContext(ctx, `
		UPDATE tasks SET status = 'running', progress = 'Starting', started_at = ?, updated_at = ?
		WHERE id = (
			SELECT q.id FROM tasks q
			WHERE q.status = 'queued'
			  AND NOT EXISTS (SELECT 1 FROM tasks r WHERE r.status = 'running')
			  AND NOT EXISTS (SELECT 1 FROM tasks ur WHERE ur.status = 'running' AND ur.user_id = q.user_id)
			ORDER BY q.queued_at, q.id LIMIT 1
		)
		RETURNING id, user_id, title, prompt, status, progress, result_text, error_code,
		          error_message, openclaw_session_key, agent_id, COALESCE(retry_of_task_id, ''), run_prompt, attempt_count,
		          created_at, updated_at, COALESCE(queued_at, 0), COALESCE(started_at, 0), COALESCE(finished_at, 0)`, stamp, stamp)
	task, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrTaskNotFound
	}
	if err != nil {
		return Task{}, fmt.Errorf("claim task: %w", err)
	}
	return task, nil
}

func (s *Store) UpdateTaskProgress(ctx context.Context, taskID, progress string, now time.Time) error {
	if len(progress) > 200 {
		progress = progress[:200]
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET progress = ?, updated_at = ? WHERE id = ? AND status = 'running'`, progress, now.UTC().UnixMilli(), taskID)
	return err
}

func (s *Store) FinishTask(ctx context.Context, taskID, status, resultText, errorCode, errorMessage string, now time.Time) error {
	if status != "completed" && status != "failed" && status != "cancelled" && status != "interrupted" {
		return ErrTaskInvalid
	}
	if len(resultText) > MaxTaskPromptBytes*4 {
		resultText = resultText[:MaxTaskPromptBytes*4]
	}
	stamp := now.UTC().UnixMilli()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin finish task: %w", err)
	}
	var userID, runPrompt string
	var sequence, createdAt int64
	if err := tx.QueryRowContext(ctx, `SELECT user_id, run_prompt, attempt_count, COALESCE(started_at, updated_at) FROM tasks WHERE id = ? AND status = 'running'`, taskID).
		Scan(&userID, &runPrompt, &sequence, &createdAt); err != nil {
		_ = tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return ErrTaskStateConflict
		}
		return fmt.Errorf("load task attempt: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, progress = '', result_text = ?, error_code = ?, error_message = ?,
		                 finished_at = ?, updated_at = ?
		WHERE id = ? AND status = 'running'`, status, resultText, errorCode, errorMessage, stamp, stamp, taskID)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("finish task: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		_ = tx.Rollback()
		return ErrTaskStateConflict
	}
	attemptID, err := newID("run")
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO task_attempts (id, user_id, task_id, sequence, prompt, status, result_text, error_code, error_message, created_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		attemptID, userID, taskID, sequence, runPrompt, status, resultText, errorCode, errorMessage, createdAt, stamp); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("record task attempt: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit finish task: %w", err)
	}
	return nil
}

func (s *Store) ListTaskAttempts(ctx context.Context, userID, taskID string) ([]TaskAttempt, error) {
	if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, task_id, sequence, prompt, status, result_text, error_code, error_message, created_at, finished_at
		FROM task_attempts WHERE task_id = ? AND user_id = ? ORDER BY sequence DESC`, taskID, userID)
	if err != nil {
		return nil, fmt.Errorf("list task attempts: %w", err)
	}
	defer rows.Close()
	result := make([]TaskAttempt, 0)
	for rows.Next() {
		var value TaskAttempt
		var created, finished int64
		if err := rows.Scan(&value.ID, &value.UserID, &value.TaskID, &value.Sequence, &value.Prompt, &value.Status,
			&value.ResultText, &value.ErrorCode, &value.ErrorMessage, &created, &finished); err != nil {
			return nil, err
		}
		value.CreatedAt = time.UnixMilli(created).UTC()
		value.FinishedAt = time.UnixMilli(finished).UTC()
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) CancelTask(ctx context.Context, userID, taskID string, now time.Time) (Task, error) {
	stamp := now.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET status = 'cancelled', progress = '', error_code = 'task_cancelled',
		                 error_message = 'Cancelled by user', finished_at = ?, updated_at = ?
		WHERE id = ? AND user_id = ? AND status IN ('queued', 'running')`, stamp, stamp, taskID, userID)
	if err != nil {
		return Task{}, fmt.Errorf("cancel task: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
			return Task{}, err
		}
		return Task{}, ErrTaskStateConflict
	}
	return s.TaskForUser(ctx, userID, taskID)
}

func (s *Store) RecoverInterruptedTasks(ctx context.Context, now time.Time) (int64, error) {
	stamp := now.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET status = 'interrupted', progress = '', error_code = 'service_restarted',
		                 error_message = 'Service restarted while task was running', finished_at = ?, updated_at = ?
		WHERE status = 'running'`, stamp, stamp)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted tasks: %w", err)
	}
	return result.RowsAffected()
}

func (s *Store) AddTaskInput(ctx context.Context, input TaskInput) (TaskInput, error) {
	stamp := input.CreatedAt.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO task_inputs (id, user_id, task_id, display_name, extension, media_type, size_bytes, sha256, relative_path, processing_mode, warning, created_at)
		SELECT ?, t.user_id, t.id, ?, ?, ?, ?, ?, ?, ?, ?, ? FROM tasks t
		WHERE t.id = ? AND t.user_id = ? AND t.status = 'draft'
		  AND ? > 0
		  AND ? <= ?
		  AND COALESCE((SELECT SUM(i.size_bytes) FROM task_inputs i WHERE i.task_id = t.id), 0) <= ? - ?`,
		input.ID, input.DisplayName, input.Extension, input.MediaType, input.SizeBytes, input.SHA256,
		input.RelativePath, input.ProcessingMode, input.Warning, stamp, input.TaskID, input.UserID,
		input.SizeBytes, input.SizeBytes, MaxTaskInputBytes, MaxTaskInputBytes, input.SizeBytes)
	if err != nil {
		return TaskInput{}, fmt.Errorf("create task input: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		task, err := s.TaskForUser(ctx, input.UserID, input.TaskID)
		if err != nil {
			return TaskInput{}, err
		}
		if task.Status != "draft" {
			return TaskInput{}, ErrTaskStateConflict
		}
		return TaskInput{}, ErrTaskInputLimit
	}
	return s.TaskInputForUser(ctx, input.UserID, input.TaskID, input.ID)
}

func (s *Store) TaskInputForUser(ctx context.Context, userID, taskID, inputID string) (TaskInput, error) {
	row := s.db.QueryRowContext(ctx, taskInputSelect+" WHERE id = ? AND task_id = ? AND user_id = ?", inputID, taskID, userID)
	value, err := scanTaskInput(row)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskInput{}, ErrTaskInputNotFound
	}
	return value, err
}

func (s *Store) ListTaskInputs(ctx context.Context, userID, taskID string) ([]TaskInput, error) {
	if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, taskInputSelect+" WHERE task_id = ? AND user_id = ? ORDER BY created_at, id", taskID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]TaskInput, 0)
	for rows.Next() {
		value, err := scanTaskInput(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) DeleteTaskInput(ctx context.Context, userID, taskID, inputID string) (TaskInput, error) {
	value, err := s.TaskInputForUser(ctx, userID, taskID, inputID)
	if err != nil {
		return TaskInput{}, err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM task_inputs WHERE id = ? AND task_id = ? AND user_id = ? AND EXISTS (SELECT 1 FROM tasks WHERE id = ? AND user_id = ? AND status = 'draft')`, inputID, taskID, userID, taskID, userID)
	if err != nil {
		return TaskInput{}, err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return TaskInput{}, ErrTaskStateConflict
	}
	return value, nil
}

func (s *Store) AddTaskOutput(ctx context.Context, output TaskOutput) (TaskOutput, error) {
	stamp := output.CreatedAt.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO task_outputs (id, user_id, task_id, display_name, extension, media_type, size_bytes, sha256, relative_path, created_at)
		SELECT ?, t.user_id, t.id, ?, ?, ?, ?, ?, ?, ? FROM tasks t
		WHERE t.id = ? AND t.user_id = ? AND t.status = 'running'`,
		output.ID, output.DisplayName, output.Extension, output.MediaType, output.SizeBytes, output.SHA256,
		output.RelativePath, stamp, output.TaskID, output.UserID)
	if err != nil {
		return TaskOutput{}, fmt.Errorf("create task output: %w", err)
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return TaskOutput{}, ErrTaskStateConflict
	}
	return s.TaskOutputForUser(ctx, output.UserID, output.TaskID, output.ID)
}

func (s *Store) TaskOutputForUser(ctx context.Context, userID, taskID, outputID string) (TaskOutput, error) {
	row := s.db.QueryRowContext(ctx, taskOutputSelect+" WHERE id = ? AND task_id = ? AND user_id = ?", outputID, taskID, userID)
	value, err := scanTaskOutput(row)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskOutput{}, ErrTaskOutputNotFound
	}
	return value, err
}

func (s *Store) ListTaskOutputs(ctx context.Context, userID, taskID string) ([]TaskOutput, error) {
	if _, err := s.TaskForUser(ctx, userID, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, taskOutputSelect+" WHERE task_id = ? AND user_id = ? ORDER BY created_at, id", taskID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]TaskOutput, 0)
	for rows.Next() {
		value, err := scanTaskOutput(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func (s *Store) DeleteTaskOutput(ctx context.Context, userID, taskID, outputID string) (TaskOutput, error) {
	value, err := s.TaskOutputForUser(ctx, userID, taskID, outputID)
	if err != nil {
		return TaskOutput{}, err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM task_outputs WHERE id = ? AND task_id = ? AND user_id = ?`, outputID, taskID, userID)
	if err != nil {
		return TaskOutput{}, err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return TaskOutput{}, ErrTaskOutputNotFound
	}
	return value, nil
}

func (s *Store) DeleteTask(ctx context.Context, userID, taskID string) (TaskFiles, error) {
	task, err := s.TaskForUser(ctx, userID, taskID)
	if err != nil {
		return TaskFiles{}, err
	}
	if task.Status == "running" {
		return TaskFiles{}, ErrTaskStateConflict
	}
	inputs, err := s.ListTaskInputs(ctx, userID, taskID)
	if err != nil {
		return TaskFiles{}, err
	}
	outputs, err := s.ListTaskOutputs(ctx, userID, taskID)
	if err != nil {
		return TaskFiles{}, err
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ? AND user_id = ? AND status <> 'running'`, taskID, userID)
	if err != nil {
		return TaskFiles{}, err
	}
	if affected, _ := result.RowsAffected(); affected != 1 {
		return TaskFiles{}, ErrTaskStateConflict
	}
	return TaskFiles{Inputs: inputs, Outputs: outputs}, nil
}

func (s *Store) UserStorageBytes(ctx context.Context, userID string) (int64, error) {
	var total int64
	err := s.db.QueryRowContext(ctx, `
		SELECT
		  COALESCE((SELECT SUM(size_bytes) FROM attachments WHERE user_id = ?), 0) +
		  COALESCE((SELECT SUM(size_bytes) FROM task_inputs WHERE user_id = ?), 0) +
		  COALESCE((SELECT SUM(size_bytes) FROM task_outputs WHERE user_id = ?), 0)`, userID, userID, userID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("sum user storage bytes: %w", err)
	}
	return total, nil
}

const taskSelect = `SELECT id, user_id, title, prompt, status, progress, result_text, error_code, error_message,
 openclaw_session_key, agent_id, COALESCE(retry_of_task_id, ''), run_prompt, attempt_count, created_at, updated_at,
 COALESCE(queued_at, 0), COALESCE(started_at, 0), COALESCE(finished_at, 0) FROM tasks`

type scanner interface{ Scan(...any) error }

func scanTask(row scanner) (Task, error) {
	var task Task
	var created, updated, queued, started, finished int64
	err := row.Scan(&task.ID, &task.UserID, &task.Title, &task.Prompt, &task.Status, &task.Progress,
		&task.ResultText, &task.ErrorCode, &task.ErrorMessage, &task.SessionKey, &task.AgentID, &task.RetryOfTaskID, &task.RunPrompt, &task.AttemptCount,
		&created, &updated, &queued, &started, &finished)
	if err != nil {
		return Task{}, err
	}
	task.CreatedAt, task.UpdatedAt = time.UnixMilli(created).UTC(), time.UnixMilli(updated).UTC()
	if queued > 0 {
		value := time.UnixMilli(queued).UTC()
		task.QueuedAt = &value
	}
	if started > 0 {
		value := time.UnixMilli(started).UTC()
		task.StartedAt = &value
	}
	if finished > 0 {
		value := time.UnixMilli(finished).UTC()
		task.FinishedAt = &value
	}
	return task, nil
}

const taskInputSelect = `SELECT id, user_id, task_id, display_name, extension, media_type, size_bytes, sha256, relative_path, processing_mode, warning, created_at FROM task_inputs`

func scanTaskInput(row scanner) (TaskInput, error) {
	var value TaskInput
	var created int64
	err := row.Scan(&value.ID, &value.UserID, &value.TaskID, &value.DisplayName, &value.Extension,
		&value.MediaType, &value.SizeBytes, &value.SHA256, &value.RelativePath, &value.ProcessingMode, &value.Warning, &created)
	if err != nil {
		return TaskInput{}, err
	}
	value.CreatedAt = time.UnixMilli(created).UTC()
	return value, nil
}

const taskOutputSelect = `SELECT id, user_id, task_id, display_name, extension, media_type, size_bytes, sha256, relative_path, created_at FROM task_outputs`

func scanTaskOutput(row scanner) (TaskOutput, error) {
	var value TaskOutput
	var created int64
	err := row.Scan(&value.ID, &value.UserID, &value.TaskID, &value.DisplayName, &value.Extension,
		&value.MediaType, &value.SizeBytes, &value.SHA256, &value.RelativePath, &created)
	if err != nil {
		return TaskOutput{}, err
	}
	value.CreatedAt = time.UnixMilli(created).UTC()
	return value, nil
}
