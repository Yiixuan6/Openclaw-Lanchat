package store

import (
	"context"
	"fmt"
	"time"
)

type AuditEvent struct {
	ID          string    `json:"id"`
	OccurredAt  time.Time `json:"occurredAt"`
	ActorUserID string    `json:"actorUserId,omitempty"`
	EventType   string    `json:"eventType"`
	Outcome     string    `json:"outcome"`
	ClientIP    string    `json:"clientIp,omitempty"`
	ResourceID  string    `json:"resourceId,omitempty"`
	ErrorCode   string    `json:"errorCode,omitempty"`
	Details     string    `json:"details,omitempty"`
}

func (s *Store) AppendAudit(ctx context.Context, event AuditEvent) error {
	if event.EventType == "" || (event.Outcome != "success" && event.Outcome != "failure") {
		return fmt.Errorf("invalid audit event")
	}
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now()
	}
	id, err := newID("aud")
	if err != nil {
		return err
	}
	event.ID = id
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO audit_events (
			id, occurred_at, actor_user_id, event_type, outcome,
			client_ip, resource_id, error_code, details
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID,
		event.OccurredAt.UTC().UnixMilli(),
		nullableString(event.ActorUserID),
		event.EventType,
		event.Outcome,
		event.ClientIP,
		event.ResourceID,
		event.ErrorCode,
		event.Details,
	)
	if err != nil {
		return fmt.Errorf("append audit event: %w", err)
	}
	return nil
}

func (s *Store) RecentAudit(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit < 1 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, occurred_at, COALESCE(actor_user_id, ''), event_type,
		       outcome, client_ip, resource_id, error_code, details
		FROM audit_events
		ORDER BY occurred_at DESC, id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()
	events := make([]AuditEvent, 0)
	for rows.Next() {
		var event AuditEvent
		var occurredAt int64
		if err := rows.Scan(
			&event.ID,
			&occurredAt,
			&event.ActorUserID,
			&event.EventType,
			&event.Outcome,
			&event.ClientIP,
			&event.ResourceID,
			&event.ErrorCode,
			&event.Details,
		); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		event.OccurredAt = time.UnixMilli(occurredAt).UTC()
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}
	return events, nil
}

func (s *Store) UserCount(ctx context.Context) (int64, error) {
	var count int64
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
}
