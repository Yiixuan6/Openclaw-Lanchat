package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

var (
	ErrAttachmentNotFound = errors.New("attachment not found")
	ErrAttachmentInUse    = errors.New("attachment is already attached to a message")
)

const MaxConversationOutputSelection = 50

type Attachment struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversationId"`
	MessageID      string    `json:"messageId,omitempty"`
	DisplayName    string    `json:"name"`
	Extension      string    `json:"extension"`
	MediaType      string    `json:"mediaType"`
	SizeBytes      int64     `json:"sizeBytes"`
	SHA256         string    `json:"sha256"`
	ProcessingMode string    `json:"processingMode"`
	Warning        string    `json:"warning,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	AttachedAt     time.Time `json:"attachedAt,omitempty"`
	RelativePath   string    `json:"-"`
	UserID         string    `json:"-"`
}

func (s *Store) UserAttachmentBytes(ctx context.Context, userID string) (int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(size_bytes), 0) FROM attachments WHERE user_id = ?", userID,
	).Scan(&total); err != nil {
		return 0, fmt.Errorf("sum user attachment bytes: %w", err)
	}
	return total, nil
}

func (s *Store) CreateAttachment(ctx context.Context, attachment Attachment) (Attachment, error) {
	stamp := attachment.CreatedAt.UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO attachments (
			id, user_id, conversation_id, display_name, extension, media_type,
			size_bytes, sha256, relative_path, processing_mode, warning, created_at
		)
		SELECT ?, c.user_id, c.id, ?, ?, ?, ?, ?, ?, ?, ?, ?
		FROM conversations c WHERE c.id = ? AND c.user_id = ?`,
		attachment.ID, attachment.DisplayName, attachment.Extension, attachment.MediaType,
		attachment.SizeBytes, attachment.SHA256, attachment.RelativePath,
		attachment.ProcessingMode, attachment.Warning, stamp,
		attachment.ConversationID, attachment.UserID,
	)
	if err != nil {
		return Attachment{}, fmt.Errorf("create attachment: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return Attachment{}, fmt.Errorf("read attachment insert result: %w", err)
	}
	if affected != 1 {
		return Attachment{}, ErrConversationNotFound
	}
	return s.AttachmentForUser(ctx, attachment.UserID, attachment.ConversationID, attachment.ID)
}

// CreateAssistantAttachments binds already validated, application-owned files
// to one completed assistant message in the authenticated user's conversation.
func (s *Store) CreateAssistantAttachments(ctx context.Context, userID, conversationID, messageID string, attachments []Attachment) ([]Attachment, error) {
	if len(attachments) == 0 {
		return []Attachment{}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin assistant attachment insert: %w", err)
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM messages m
			JOIN conversations c ON c.id = m.conversation_id
			WHERE m.id = ? AND m.conversation_id = ? AND m.role = 'assistant'
			  AND m.status = 'completed' AND c.user_id = ?
		)`, messageID, conversationID, userID).Scan(&exists); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("verify assistant attachment owner: %w", err)
	}
	if !exists {
		_ = tx.Rollback()
		return nil, ErrConversationNotFound
	}
	created := make([]Attachment, 0, len(attachments))
	for _, item := range attachments {
		stamp := item.CreatedAt.UTC().UnixMilli()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO attachments (
				id, user_id, conversation_id, message_id, display_name, extension,
				media_type, size_bytes, sha256, relative_path, processing_mode,
				warning, created_at, attached_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			item.ID, userID, conversationID, messageID, item.DisplayName, item.Extension,
			item.MediaType, item.SizeBytes, item.SHA256, item.RelativePath, item.ProcessingMode,
			item.Warning, stamp, stamp,
		); err != nil {
			_ = tx.Rollback()
			return nil, fmt.Errorf("create assistant attachment: %w", err)
		}
		item.UserID = userID
		item.ConversationID = conversationID
		item.MessageID = messageID
		item.AttachedAt = item.CreatedAt.UTC()
		created = append(created, item)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit assistant attachments: %w", err)
	}
	return created, nil
}

func (s *Store) AttachmentForUser(ctx context.Context, userID, conversationID, attachmentID string) (Attachment, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
		       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
		       a.relative_path, a.processing_mode, a.warning, a.created_at,
		       COALESCE(a.attached_at, 0)
		FROM attachments a
		WHERE a.id = ? AND a.conversation_id = ? AND a.user_id = ?`,
		attachmentID, conversationID, userID)
	attachment, err := scanAttachment(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Attachment{}, ErrAttachmentNotFound
	}
	if err != nil {
		return Attachment{}, fmt.Errorf("get attachment: %w", err)
	}
	return attachment, nil
}

func (s *Store) ListAttachments(ctx context.Context, userID, conversationID string) ([]Attachment, error) {
	if _, err := s.ConversationForUser(ctx, userID, conversationID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
		       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
		       a.relative_path, a.processing_mode, a.warning, a.created_at,
		       COALESCE(a.attached_at, 0)
		FROM attachments a
		WHERE a.conversation_id = ? AND a.user_id = ?
		ORDER BY a.created_at, a.id`, conversationID, userID)
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	defer rows.Close()
	attachments := make([]Attachment, 0)
	for rows.Next() {
		attachment, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan attachment: %w", err)
		}
		attachments = append(attachments, attachment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate attachments: %w", err)
	}
	return attachments, nil
}

// ListConversationOutputs returns only files attached to assistant messages in
// the authenticated user's conversation. User uploads are intentionally
// excluded from the virtual output folder.
func (s *Store) ListConversationOutputs(ctx context.Context, userID, conversationID string) ([]Attachment, error) {
	if _, err := s.ConversationForUser(ctx, userID, conversationID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
		       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
		       a.relative_path, a.processing_mode, a.warning, a.created_at,
		       COALESCE(a.attached_at, 0)
		FROM attachments a
		JOIN messages m ON m.id = a.message_id AND m.conversation_id = a.conversation_id
		JOIN conversations c ON c.id = a.conversation_id
		WHERE a.conversation_id = ? AND a.user_id = ? AND c.user_id = ?
		  AND m.role = 'assistant' AND m.status = 'completed'
		ORDER BY a.created_at DESC, a.id DESC`, conversationID, userID, userID)
	if err != nil {
		return nil, fmt.Errorf("list conversation outputs: %w", err)
	}
	defer rows.Close()
	outputs := make([]Attachment, 0)
	for rows.Next() {
		output, err := scanAttachment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan conversation output: %w", err)
		}
		outputs = append(outputs, output)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate conversation outputs: %w", err)
	}
	return outputs, nil
}

// ConversationOutputsForUser resolves a bounded selection while preserving
// caller order and re-checking ownership plus assistant-message provenance.
func (s *Store) ConversationOutputsForUser(ctx context.Context, userID, conversationID string, outputIDs []string) ([]Attachment, error) {
	if len(outputIDs) == 0 || len(outputIDs) > MaxConversationOutputSelection || hasDuplicateStrings(outputIDs) {
		return nil, ErrAttachmentNotFound
	}
	if _, err := s.ConversationForUser(ctx, userID, conversationID); err != nil {
		return nil, err
	}
	outputs := make([]Attachment, 0, len(outputIDs))
	for _, outputID := range outputIDs {
		row := s.db.QueryRowContext(ctx, `
			SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
			       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
			       a.relative_path, a.processing_mode, a.warning, a.created_at,
			       COALESCE(a.attached_at, 0)
			FROM attachments a
			JOIN messages m ON m.id = a.message_id AND m.conversation_id = a.conversation_id
			JOIN conversations c ON c.id = a.conversation_id
			WHERE a.id = ? AND a.conversation_id = ? AND a.user_id = ? AND c.user_id = ?
			  AND m.role = 'assistant' AND m.status = 'completed'`,
			outputID, conversationID, userID, userID)
		output, err := scanAttachment(row)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAttachmentNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("get conversation output: %w", err)
		}
		outputs = append(outputs, output)
	}
	return outputs, nil
}

func (s *Store) UnattachedAttachmentsForTurn(ctx context.Context, userID, conversationID string, attachmentIDs []string) ([]Attachment, error) {
	if len(attachmentIDs) > MaxMessageAttachments || hasDuplicateStrings(attachmentIDs) {
		return nil, ErrAttachmentNotFound
	}
	if _, err := s.ConversationForUser(ctx, userID, conversationID); err != nil {
		return nil, err
	}
	attachments := make([]Attachment, 0, len(attachmentIDs))
	for _, attachmentID := range attachmentIDs {
		row := s.db.QueryRowContext(ctx, `
			SELECT a.id, a.user_id, a.conversation_id, COALESCE(a.message_id, ''),
			       a.display_name, a.extension, a.media_type, a.size_bytes, a.sha256,
			       a.relative_path, a.processing_mode, a.warning, a.created_at,
			       COALESCE(a.attached_at, 0)
			FROM attachments a
			WHERE a.id = ? AND a.conversation_id = ? AND a.user_id = ? AND a.message_id IS NULL`,
			attachmentID, conversationID, userID)
		attachment, err := scanAttachment(row)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrAttachmentNotFound
		}
		if err != nil {
			return nil, fmt.Errorf("get turn attachment: %w", err)
		}
		attachments = append(attachments, attachment)
	}
	return attachments, nil
}

func (s *Store) DeleteUnattachedAttachment(ctx context.Context, userID, conversationID, attachmentID string) (Attachment, error) {
	attachment, err := s.AttachmentForUser(ctx, userID, conversationID, attachmentID)
	if err != nil {
		return Attachment{}, err
	}
	if attachment.MessageID != "" {
		return Attachment{}, ErrAttachmentInUse
	}
	result, err := s.db.ExecContext(ctx, `
		DELETE FROM attachments
		WHERE id = ? AND conversation_id = ? AND user_id = ? AND message_id IS NULL`,
		attachmentID, conversationID, userID)
	if err != nil {
		return Attachment{}, fmt.Errorf("delete attachment: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil || affected != 1 {
		if err != nil {
			return Attachment{}, fmt.Errorf("read attachment delete result: %w", err)
		}
		return Attachment{}, ErrAttachmentInUse
	}
	return attachment, nil
}

type attachmentScanner interface {
	Scan(dest ...any) error
}

func scanAttachment(scanner attachmentScanner) (Attachment, error) {
	var attachment Attachment
	var createdAt, attachedAt int64
	err := scanner.Scan(
		&attachment.ID, &attachment.UserID, &attachment.ConversationID, &attachment.MessageID,
		&attachment.DisplayName, &attachment.Extension, &attachment.MediaType,
		&attachment.SizeBytes, &attachment.SHA256, &attachment.RelativePath,
		&attachment.ProcessingMode, &attachment.Warning, &createdAt, &attachedAt,
	)
	if err != nil {
		return Attachment{}, err
	}
	attachment.CreatedAt = time.UnixMilli(createdAt).UTC()
	if attachedAt > 0 {
		attachment.AttachedAt = time.UnixMilli(attachedAt).UTC()
	}
	return attachment, nil
}
