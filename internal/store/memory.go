package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var ErrMemoryVersionConflict = errors.New("memory version conflict")

type MemoryState struct {
	Version      int64
	AutoEnabled  bool
	PendingTurns int
	UpdatedAt    *time.Time
	GeneratedAt  *time.Time
}

type MemoryJob struct {
	UserID     string
	Username   string
	Nickname   string
	Department string
	Version    int64
}

type MemorySourceMessage struct {
	Role      string
	Content   string
	CreatedAt time.Time
}

func (s *Store) UserByID(ctx context.Context, userID string) (User, error) {
	var user User
	var disabled int
	var createdAt, updatedAt int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, nickname, department, disabled, auth_version, created_at, updated_at
		FROM users WHERE id = ?`, userID).Scan(
		&user.ID, &user.Username, &user.Nickname, &user.Department, &disabled,
		&user.AuthVersion, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find user by id: %w", err)
	}
	user.Disabled = disabled == 1
	user.CreatedAt = time.UnixMilli(createdAt).UTC()
	user.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return user, nil
}

func (s *Store) MarkMemoryTurn(ctx context.Context, userID string, force bool, now time.Time) error {
	forceValue := 0
	if force {
		forceValue = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_memories (user_id, pending_turns, force_requested, requested_at)
		VALUES (?, 1, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			pending_turns = pending_turns + 1,
			force_requested = MAX(force_requested, excluded.force_requested),
			requested_at = excluded.requested_at`,
		userID, forceValue, now.UTC().UnixMilli())
	if err != nil {
		return fmt.Errorf("mark memory turn: %w", err)
	}
	return nil
}

func (s *Store) DeferMemoryJob(ctx context.Context, userID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE user_memories SET force_requested = 0, requested_at = ? WHERE user_id = ?`,
		now.UTC().UnixMilli(), userID)
	if err != nil {
		return fmt.Errorf("defer memory job: %w", err)
	}
	return nil
}

func (s *Store) NextMemoryJob(ctx context.Context, threshold int, idleBefore time.Time) (MemoryJob, error) {
	var job MemoryJob
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.nickname, u.department, m.version
		FROM user_memories m
		JOIN users u ON u.id = m.user_id
		WHERE u.disabled = 0 AND m.pending_turns > 0
		  AND (m.force_requested = 1 OR (m.auto_enabled = 1 AND (m.pending_turns >= ? OR m.requested_at <= ?)))
		ORDER BY m.force_requested DESC, m.pending_turns DESC, m.requested_at, u.id
		LIMIT 1`, threshold, idleBefore.UTC().UnixMilli()).Scan(
		&job.UserID, &job.Username, &job.Nickname, &job.Department, &job.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return MemoryJob{}, sql.ErrNoRows
	}
	if err != nil {
		return MemoryJob{}, fmt.Errorf("select memory job: %w", err)
	}
	return job, nil
}

func (s *Store) CompleteMemoryJob(ctx context.Context, userID string, version int64, digest string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE user_memories
		SET version = ?, content_sha256 = ?, pending_turns = 0, force_requested = 0,
			requested_at = NULL, updated_at = ?, generated_at = ?
		WHERE user_id = ? AND version = ?`,
		version, digest, now.UTC().UnixMilli(), now.UTC().UnixMilli(), userID, version-1)
	if err != nil {
		return fmt.Errorf("complete memory job: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read memory completion result: %w", err)
	}
	if affected != 1 {
		return ErrMemoryVersionConflict
	}
	return nil
}

func (s *Store) MemoryState(ctx context.Context, userID string) (MemoryState, error) {
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO user_memories (user_id) VALUES (?) ON CONFLICT(user_id) DO NOTHING`, userID); err != nil {
		return MemoryState{}, fmt.Errorf("initialize memory state: %w", err)
	}
	var state MemoryState
	var autoEnabled int
	var updatedAt, generatedAt sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT version, auto_enabled, pending_turns, updated_at, generated_at
		FROM user_memories WHERE user_id = ?`, userID).Scan(
		&state.Version, &autoEnabled, &state.PendingTurns, &updatedAt, &generatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return MemoryState{}, ErrUserNotFound
	}
	if err != nil {
		return MemoryState{}, fmt.Errorf("read memory state: %w", err)
	}
	state.AutoEnabled = autoEnabled == 1
	if updatedAt.Valid {
		value := time.UnixMilli(updatedAt.Int64).UTC()
		state.UpdatedAt = &value
	}
	if generatedAt.Valid {
		value := time.UnixMilli(generatedAt.Int64).UTC()
		state.GeneratedAt = &value
	}
	return state, nil
}

func (s *Store) ReplaceMemoryContent(ctx context.Context, userID string, expectedVersion int64, digest string, now time.Time) (int64, error) {
	state, err := s.MemoryState(ctx, userID)
	if err != nil {
		return 0, err
	}
	if state.Version != expectedVersion {
		return 0, ErrMemoryVersionConflict
	}
	newVersion := expectedVersion + 1
	result, err := s.db.ExecContext(ctx, `
		UPDATE user_memories
		SET version = ?, content_sha256 = ?, pending_turns = 0, force_requested = 0,
			requested_at = NULL, updated_at = ?
		WHERE user_id = ? AND version = ?`,
		newVersion, digest, now.UTC().UnixMilli(), userID, expectedVersion)
	if err != nil {
		return 0, fmt.Errorf("replace memory metadata: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read memory replacement result: %w", err)
	}
	if affected != 1 {
		return 0, ErrMemoryVersionConflict
	}
	return newVersion, nil
}

func (s *Store) SetMemoryAutoEnabled(ctx context.Context, userID string, enabled bool) error {
	if _, err := s.MemoryState(ctx, userID); err != nil {
		return err
	}
	value := 0
	if enabled {
		value = 1
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE user_memories SET auto_enabled = ? WHERE user_id = ?`, value, userID); err != nil {
		return fmt.Errorf("set automatic memory state: %w", err)
	}
	return nil
}

func (s *Store) RequestMemoryGeneration(ctx context.Context, userID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_memories (user_id, pending_turns, force_requested, requested_at)
		VALUES (?, 1, 1, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			pending_turns = MAX(pending_turns, 1), force_requested = 1,
			requested_at = excluded.requested_at`, userID, now.UTC().UnixMilli())
	if err != nil {
		return fmt.Errorf("request memory generation: %w", err)
	}
	return nil
}

func (s *Store) RecentCompletedMemoryMessages(ctx context.Context, userID string, limit int) ([]MemorySourceMessage, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid memory message limit")
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT role, content, created_at FROM (
			SELECT m.role, m.content, m.created_at, m.id
			FROM messages m
			JOIN conversations c ON c.id = m.conversation_id
			WHERE c.user_id = ? AND m.status = 'completed' AND m.role IN ('user', 'assistant')
			ORDER BY m.created_at DESC, m.id DESC
			LIMIT ?
		) ORDER BY created_at, id`, userID, limit)
	if err != nil {
		return nil, fmt.Errorf("list memory source messages: %w", err)
	}
	defer rows.Close()
	result := make([]MemorySourceMessage, 0, limit)
	for rows.Next() {
		var item MemorySourceMessage
		var stamp int64
		if err := rows.Scan(&item.Role, &item.Content, &stamp); err != nil {
			return nil, fmt.Errorf("scan memory source message: %w", err)
		}
		item.CreatedAt = time.UnixMilli(stamp).UTC()
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate memory source messages: %w", err)
	}
	return result, nil
}
