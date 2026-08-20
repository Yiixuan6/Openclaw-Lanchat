package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxConversationTitleRunes = 120
	MaxMessageBytes           = 64 * 1024
	MaxHistoryMessages        = 500
	MaxMessageAttachments     = 3
	MaxReplayMessages         = 48
	MaxReplayBytes            = 256 * 1024
)

var (
	ErrConversationNotFound = errors.New("conversation not found")
	ErrInvalidTitle         = errors.New("conversation title must contain 1 to 120 characters")
	ErrInvalidMessage       = errors.New("message must contain 1 to 65536 bytes")
)

type Conversation struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	Archived  bool      `json:"archived"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type ConversationRecord struct {
	Conversation
	UserID             string `json:"-"`
	OpenClawSessionKey string `json:"-"`
	AgentID            string `json:"-"`
}

type Message struct {
	ID                 string       `json:"id"`
	ConversationID     string       `json:"conversationId"`
	Role               string       `json:"role"`
	Content            string       `json:"content"`
	Status             string       `json:"status"`
	OpenClawResponseID string       `json:"-"`
	CreatedAt          time.Time    `json:"createdAt"`
	Attachments        []Attachment `json:"attachments,omitempty"`
}

func (s *Store) CreateConversation(ctx context.Context, userID, title string, now time.Time) (Conversation, error) {
	if strings.TrimSpace(title) == "" {
		title = "新对话"
	}
	normalizedTitle, err := validateTitle(title)
	if err != nil {
		return Conversation{}, err
	}
	id, err := newID("cnv")
	if err != nil {
		return Conversation{}, err
	}
	random := make([]byte, 18)
	if _, err := rand.Read(random); err != nil {
		return Conversation{}, fmt.Errorf("generate OpenClaw session key: %w", err)
	}
	sessionKey := "lan-chat:" + userID + ":" + base64.RawURLEncoding.EncodeToString(random)
	now = now.UTC()
	stamp := now.UnixMilli()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO conversations (id, user_id, title, openclaw_session_key, agent_id, created_at, updated_at)
		SELECT ?, id, ?, ?,
		       CASE department
		         WHEN 'technology' THEN 'lan-technology'
		         WHEN 'business' THEN 'lan-business'
		         ELSE 'lan-assistant'
		       END,
		       ?, ?
		FROM users WHERE id = ? AND disabled = 0`,
		id, normalizedTitle, sessionKey, stamp, stamp, userID,
	)
	if err != nil {
		return Conversation{}, fmt.Errorf("create conversation: %w", err)
	}
	var exists int
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM conversations WHERE id = ? AND user_id = ?)", id, userID).Scan(&exists); err != nil {
		return Conversation{}, fmt.Errorf("verify conversation creation: %w", err)
	}
	if exists != 1 {
		return Conversation{}, ErrUserNotFound
	}
	return Conversation{ID: id, Title: normalizedTitle, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) ListConversations(ctx context.Context, userID string) ([]Conversation, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, archived, created_at, updated_at
		FROM conversations
		WHERE user_id = ?
		ORDER BY updated_at DESC, id DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list conversations: %w", err)
	}
	defer rows.Close()
	conversations := make([]Conversation, 0)
	for rows.Next() {
		conversation, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		conversations = append(conversations, conversation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conversations: %w", err)
	}
	return conversations, nil
}

func (s *Store) ConversationForUser(ctx context.Context, userID, conversationID string) (ConversationRecord, error) {
	var record ConversationRecord
	var archived int
	var createdAt, updatedAt int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, user_id, title, openclaw_session_key, agent_id, archived, created_at, updated_at
		FROM conversations
		WHERE id = ? AND user_id = ?`, conversationID, userID).Scan(
		&record.ID,
		&record.UserID,
		&record.Title,
		&record.OpenClawSessionKey,
		&record.AgentID,
		&archived,
		&createdAt,
		&updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ConversationRecord{}, ErrConversationNotFound
	}
	if err != nil {
		return ConversationRecord{}, fmt.Errorf("get conversation: %w", err)
	}
	record.Archived = archived == 1
	record.CreatedAt = time.UnixMilli(createdAt).UTC()
	record.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return record, nil
}

func (s *Store) RenameConversation(ctx context.Context, userID, conversationID, title string, now time.Time) (Conversation, error) {
	normalizedTitle, err := validateTitle(title)
	if err != nil {
		return Conversation{}, err
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE conversations SET title = ?, updated_at = ?
		WHERE id = ? AND user_id = ?`, normalizedTitle, now.UTC().UnixMilli(), conversationID, userID)
	if err != nil {
		return Conversation{}, fmt.Errorf("rename conversation: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		if err != nil {
			return Conversation{}, fmt.Errorf("read rename result: %w", err)
		}
		return Conversation{}, ErrConversationNotFound
	}
	record, err := s.ConversationForUser(ctx, userID, conversationID)
	return record.Conversation, err
}

func (s *Store) DeleteConversation(ctx context.Context, userID, conversationID string) error {
	result, err := s.db.ExecContext(ctx, "DELETE FROM conversations WHERE id = ? AND user_id = ?", conversationID, userID)
	if err != nil {
		return fmt.Errorf("delete conversation: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read delete result: %w", err)
	}
	if affected != 1 {
		return ErrConversationNotFound
	}
	return nil
}

func (s *Store) CreateTurn(ctx context.Context, userID, conversationID, content string, now time.Time) (Message, Message, ConversationRecord, error) {
	return s.CreateTurnWithAttachments(ctx, userID, conversationID, content, nil, now)
}

func (s *Store) CreateTurnWithAttachments(ctx context.Context, userID, conversationID, content string, attachmentIDs []string, now time.Time) (Message, Message, ConversationRecord, error) {
	content = strings.TrimSpace(content)
	if content == "" || len([]byte(content)) > MaxMessageBytes || !utf8.ValidString(content) {
		return Message{}, Message{}, ConversationRecord{}, ErrInvalidMessage
	}
	if len(attachmentIDs) > MaxMessageAttachments || hasDuplicateStrings(attachmentIDs) {
		return Message{}, Message{}, ConversationRecord{}, ErrAttachmentNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("begin turn: %w", err)
	}
	var record ConversationRecord
	var archived int
	var createdAt, updatedAt int64
	err = tx.QueryRowContext(ctx, `
		SELECT id, user_id, title, openclaw_session_key, agent_id, archived, created_at, updated_at
		FROM conversations WHERE id = ? AND user_id = ?`, conversationID, userID).Scan(
		&record.ID, &record.UserID, &record.Title, &record.OpenClawSessionKey,
		&record.AgentID, &archived, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, ErrConversationNotFound
	}
	if err != nil {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("read turn conversation: %w", err)
	}
	record.Archived = archived == 1
	record.CreatedAt = time.UnixMilli(createdAt).UTC()
	record.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	turnAttachments := make([]Attachment, 0, len(attachmentIDs))
	for _, attachmentID := range attachmentIDs {
		attachment, err := attachmentForTurnTx(ctx, tx, userID, conversationID, attachmentID)
		if errors.Is(err, sql.ErrNoRows) {
			_ = tx.Rollback()
			return Message{}, Message{}, ConversationRecord{}, ErrAttachmentNotFound
		}
		if err != nil {
			_ = tx.Rollback()
			return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("read turn attachment: %w", err)
		}
		turnAttachments = append(turnAttachments, attachment)
	}

	userMessageID, err := newID("msg")
	if err != nil {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, err
	}
	assistantMessageID, err := newID("msg")
	if err != nil {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, err
	}
	now = now.UTC()
	stamp := now.UnixMilli()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO messages (id, conversation_id, role, content, status, created_at)
		VALUES (?, ?, 'user', ?, 'completed', ?), (?, ?, 'assistant', '', 'streaming', ?)`,
		userMessageID, conversationID, content, stamp,
		assistantMessageID, conversationID, stamp+1,
	); err != nil {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("insert turn messages: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "UPDATE conversations SET updated_at = ? WHERE id = ? AND user_id = ?", stamp, conversationID, userID); err != nil {
		_ = tx.Rollback()
		return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("touch conversation: %w", err)
	}
	for _, attachmentID := range attachmentIDs {
		result, err := tx.ExecContext(ctx, `
			UPDATE attachments SET message_id = ?, attached_at = ?
			WHERE id = ? AND conversation_id = ? AND user_id = ? AND message_id IS NULL`,
			userMessageID, stamp, attachmentID, conversationID, userID)
		if err != nil {
			_ = tx.Rollback()
			return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("attach file to message: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil || affected != 1 {
			_ = tx.Rollback()
			return Message{}, Message{}, ConversationRecord{}, ErrAttachmentNotFound
		}
	}
	if err := tx.Commit(); err != nil {
		return Message{}, Message{}, ConversationRecord{}, fmt.Errorf("commit turn: %w", err)
	}
	for index := range turnAttachments {
		turnAttachments[index].MessageID = userMessageID
		turnAttachments[index].AttachedAt = now
	}
	return Message{ID: userMessageID, ConversationID: conversationID, Role: "user", Content: content, Status: "completed", CreatedAt: now, Attachments: turnAttachments},
		Message{ID: assistantMessageID, ConversationID: conversationID, Role: "assistant", Status: "streaming", CreatedAt: now.Add(time.Millisecond)},
		record, nil
}

func (s *Store) FinishAssistantMessage(ctx context.Context, userID, conversationID, messageID, content, responseID, status string, now time.Time) error {
	if status != "completed" && status != "failed" && status != "cancelled" {
		return errors.New("invalid assistant message status")
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE messages
		SET content = ?, status = ?, openclaw_response_id = ?
		WHERE id = ? AND conversation_id = ? AND role = 'assistant'
		  AND EXISTS (
			SELECT 1 FROM conversations c
			WHERE c.id = messages.conversation_id AND c.user_id = ?
		  )`, content, status, nullableString(responseID), messageID, conversationID, userID)
	if err != nil {
		return fmt.Errorf("finish assistant message: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read assistant update result: %w", err)
	}
	if affected != 1 {
		return ErrConversationNotFound
	}
	_, err = s.db.ExecContext(ctx, "UPDATE conversations SET updated_at = ? WHERE id = ? AND user_id = ?", now.UTC().UnixMilli(), conversationID, userID)
	if err != nil {
		return fmt.Errorf("touch completed conversation: %w", err)
	}
	return nil
}

func (s *Store) ListMessages(ctx context.Context, userID, conversationID string) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.conversation_id, m.role, m.content, m.status,
		       COALESCE(m.openclaw_response_id, ''), m.created_at
		FROM messages m
		JOIN conversations c ON c.id = m.conversation_id
		WHERE c.id = ? AND c.user_id = ?
		ORDER BY m.created_at, m.id
		LIMIT ?`, conversationID, userID, MaxHistoryMessages)
	if err != nil {
		return nil, fmt.Errorf("list messages: %w", err)
	}
	defer rows.Close()
	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		var createdAt int64
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.Role, &message.Content, &message.Status, &message.OpenClawResponseID, &createdAt); err != nil {
			return nil, fmt.Errorf("scan message: %w", err)
		}
		message.CreatedAt = time.UnixMilli(createdAt).UTC()
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate messages: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close message rows: %w", err)
	}
	if len(messages) > 0 {
		attachmentRows, err := s.db.QueryContext(ctx, `
			SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
			       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
			       a.relative_path, a.processing_mode, a.warning, a.created_at,
			       COALESCE(a.attached_at, 0)
			FROM attachments a
			WHERE a.conversation_id = ? AND a.user_id = ? AND a.message_id IS NOT NULL
			ORDER BY a.created_at, a.id`, conversationID, userID)
		if err != nil {
			return nil, fmt.Errorf("list message attachments: %w", err)
		}
		byMessage := make(map[string][]Attachment)
		for attachmentRows.Next() {
			attachment, err := scanAttachment(attachmentRows)
			if err != nil {
				attachmentRows.Close()
				return nil, fmt.Errorf("scan message attachment: %w", err)
			}
			byMessage[attachment.MessageID] = append(byMessage[attachment.MessageID], attachment)
		}
		if err := attachmentRows.Err(); err != nil {
			attachmentRows.Close()
			return nil, fmt.Errorf("iterate message attachments: %w", err)
		}
		attachmentRows.Close()
		for index := range messages {
			messages[index].Attachments = byMessage[messages[index].ID]
		}
	}
	if len(messages) == 0 {
		if _, err := s.ConversationForUser(ctx, userID, conversationID); err != nil {
			return nil, err
		}
	}
	return messages, nil
}

// CompletedHistoryBefore returns the newest bounded slice of authoritative
// database history before one user message. Failed, cancelled, and in-progress
// assistant placeholders are intentionally excluded; their preceding user
// messages remain so the next turn can recover context after an upstream error.
func (s *Store) CompletedHistoryBefore(ctx context.Context, userID, conversationID, beforeMessageID string) ([]Message, error) {
	var beforeRowID int64
	err := s.db.QueryRowContext(ctx, `
		SELECT m.rowid
		FROM messages m
		JOIN conversations c ON c.id = m.conversation_id
		WHERE m.id = ? AND m.conversation_id = ? AND m.role = 'user' AND c.user_id = ?`,
		beforeMessageID, conversationID, userID,
	).Scan(&beforeRowID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrConversationNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find replay history boundary: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.conversation_id, m.role, m.content, m.status,
		       COALESCE(m.openclaw_response_id, ''), m.created_at
		FROM messages m
		JOIN conversations c ON c.id = m.conversation_id
		WHERE m.conversation_id = ? AND c.user_id = ?
		  AND m.rowid < ?
		  AND m.status = 'completed'
		  AND m.role IN ('user', 'assistant')
		  AND length(m.content) > 0
		ORDER BY m.rowid DESC
		LIMIT ?`, conversationID, userID, beforeRowID, MaxReplayMessages)
	if err != nil {
		return nil, fmt.Errorf("list replay history: %w", err)
	}
	defer rows.Close()

	reversed := make([]Message, 0, MaxReplayMessages)
	totalBytes := 0
	for rows.Next() {
		var message Message
		var createdAt int64
		if err := rows.Scan(&message.ID, &message.ConversationID, &message.Role, &message.Content, &message.Status, &message.OpenClawResponseID, &createdAt); err != nil {
			return nil, fmt.Errorf("scan replay history: %w", err)
		}
		messageBytes := len([]byte(message.Content))
		if totalBytes+messageBytes > MaxReplayBytes {
			break
		}
		totalBytes += messageBytes
		message.CreatedAt = time.UnixMilli(createdAt).UTC()
		reversed = append(reversed, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate replay history: %w", err)
	}
	for left, right := 0, len(reversed)-1; left < right; left, right = left+1, right-1 {
		reversed[left], reversed[right] = reversed[right], reversed[left]
	}
	return reversed, nil
}

func attachmentForTurnTx(ctx context.Context, tx *sql.Tx, userID, conversationID, attachmentID string) (Attachment, error) {
	return scanAttachment(tx.QueryRowContext(ctx, `
		SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
		       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
		       a.relative_path, a.processing_mode, a.warning, a.created_at,
		       COALESCE(a.attached_at, 0)
		FROM attachments a
		WHERE a.id = ? AND a.conversation_id = ? AND a.user_id = ? AND a.message_id IS NULL`,
		attachmentID, conversationID, userID))
}

func hasDuplicateStrings(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if value == "" {
			return true
		}
		if _, exists := seen[value]; exists {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}

func (s *Store) RecoverInterruptedMessages(ctx context.Context) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE messages SET status = 'failed'
		WHERE role = 'assistant' AND status IN ('pending', 'streaming')`)
	if err != nil {
		return 0, fmt.Errorf("recover interrupted messages: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("read recovered message count: %w", err)
	}
	return count, nil
}

func validateTitle(title string) (string, error) {
	normalized := strings.TrimSpace(title)
	if normalized == "" || !utf8.ValidString(normalized) || utf8.RuneCountInString(normalized) > MaxConversationTitleRunes {
		return "", ErrInvalidTitle
	}
	return normalized, nil
}

type conversationScanner interface {
	Scan(dest ...any) error
}

func scanConversation(scanner conversationScanner) (Conversation, error) {
	var conversation Conversation
	var archived int
	var createdAt, updatedAt int64
	if err := scanner.Scan(&conversation.ID, &conversation.Title, &archived, &createdAt, &updatedAt); err != nil {
		return Conversation{}, fmt.Errorf("scan conversation: %w", err)
	}
	conversation.Archived = archived == 1
	conversation.CreatedAt = time.UnixMilli(createdAt).UTC()
	conversation.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return conversation, nil
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
