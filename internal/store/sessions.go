package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
)

const sessionTokenBytes = 32

var ErrInvalidSession = errors.New("invalid or expired session")

type SessionPolicy struct {
	IdleTTL     time.Duration
	AbsoluteTTL time.Duration
}

func DefaultSessionPolicy() SessionPolicy {
	return SessionPolicy{IdleTTL: 30 * time.Minute, AbsoluteTTL: 12 * time.Hour}
}

type Session struct {
	UserID            string
	CreatedAt         time.Time
	LastSeenAt        time.Time
	IdleExpiresAt     time.Time
	AbsoluteExpiresAt time.Time
}

type SessionCredentials struct {
	Token     string `json:"-"`
	CSRFToken string `json:"-"`
}

type Principal struct {
	UserID     string
	Username   string
	Nickname   string
	Department string
}

func (policy SessionPolicy) validate() error {
	if policy.IdleTTL <= 0 || policy.AbsoluteTTL <= 0 || policy.IdleTTL > policy.AbsoluteTTL {
		return errors.New("session policy requires 0 < idle TTL <= absolute TTL")
	}
	return nil
}

// CreateSession returns the only copy of the bearer token. SQLite stores only
// its SHA-256 digest, so a database read does not reveal active cookies.
func (s *Store) CreateSession(ctx context.Context, userID string, policy SessionPolicy, now time.Time) (SessionCredentials, Session, error) {
	if err := policy.validate(); err != nil {
		return SessionCredentials{}, Session{}, err
	}
	var authVersion int64
	var disabled int
	if err := s.db.QueryRowContext(ctx, "SELECT auth_version, disabled FROM users WHERE id = ?", userID).Scan(&authVersion, &disabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return SessionCredentials{}, Session{}, ErrUserNotFound
		}
		return SessionCredentials{}, Session{}, fmt.Errorf("read session user: %w", err)
	}
	if disabled == 1 {
		return SessionCredentials{}, Session{}, ErrUserDisabled
	}

	rawToken := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(rawToken); err != nil {
		return SessionCredentials{}, Session{}, fmt.Errorf("generate session token: %w", err)
	}
	rawCSRF := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(rawCSRF); err != nil {
		return SessionCredentials{}, Session{}, fmt.Errorf("generate CSRF token: %w", err)
	}
	credentials := SessionCredentials{
		Token:     base64.RawURLEncoding.EncodeToString(rawToken),
		CSRFToken: base64.RawURLEncoding.EncodeToString(rawCSRF),
	}
	tokenDigest := sha256.Sum256(rawToken)
	csrfDigest := sha256.Sum256(rawCSRF)
	now = now.UTC()
	absoluteExpiry := now.Add(policy.AbsoluteTTL)
	idleExpiry := now.Add(policy.IdleTTL)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (
			token_hash, csrf_hash, user_id, auth_version, created_at, last_seen_at,
			idle_expires_at, absolute_expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		tokenDigest[:], csrfDigest[:], userID, authVersion, now.UnixMilli(), now.UnixMilli(),
		idleExpiry.UnixMilli(), absoluteExpiry.UnixMilli(),
	)
	if err != nil {
		return SessionCredentials{}, Session{}, fmt.Errorf("create session: %w", err)
	}
	return credentials, Session{
		UserID:            userID,
		CreatedAt:         now,
		LastSeenAt:        now,
		IdleExpiresAt:     idleExpiry,
		AbsoluteExpiresAt: absoluteExpiry,
	}, nil
}

func (s *Store) ResolveSession(ctx context.Context, token string, idleTTL time.Duration, now time.Time) (Principal, error) {
	if idleTTL <= 0 {
		return Principal{}, errors.New("idle TTL must be positive")
	}
	digest, ok := sessionDigest(token)
	if !ok {
		return Principal{}, ErrInvalidSession
	}
	now = now.UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Principal{}, fmt.Errorf("begin session resolution: %w", err)
	}
	var principal Principal
	var sessionAuthVersion, userAuthVersion int64
	var disabled int
	var idleExpiry, absoluteExpiry int64
	err = tx.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.nickname, u.department, s.auth_version, u.auth_version, u.disabled,
		       s.idle_expires_at, s.absolute_expires_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ?`, digest[:]).Scan(
		&principal.UserID,
		&principal.Username,
		&principal.Nickname,
		&principal.Department,
		&sessionAuthVersion,
		&userAuthVersion,
		&disabled,
		&idleExpiry,
		&absoluteExpiry,
	)
	if errors.Is(err, sql.ErrNoRows) {
		_ = tx.Rollback()
		return Principal{}, ErrInvalidSession
	}
	if err != nil {
		_ = tx.Rollback()
		return Principal{}, fmt.Errorf("read session: %w", err)
	}

	nowMillis := now.UnixMilli()
	if disabled == 1 || sessionAuthVersion != userAuthVersion || nowMillis >= idleExpiry || nowMillis >= absoluteExpiry {
		if _, deleteErr := tx.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", digest[:]); deleteErr != nil {
			_ = tx.Rollback()
			return Principal{}, fmt.Errorf("delete invalid session: %w", deleteErr)
		}
		if err := tx.Commit(); err != nil {
			return Principal{}, fmt.Errorf("commit invalid session deletion: %w", err)
		}
		return Principal{}, ErrInvalidSession
	}

	nextIdleExpiry := now.Add(idleTTL).UnixMilli()
	if nextIdleExpiry > absoluteExpiry {
		nextIdleExpiry = absoluteExpiry
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE sessions SET last_seen_at = ?, idle_expires_at = ?
		WHERE token_hash = ?`, nowMillis, nextIdleExpiry, digest[:]); err != nil {
		_ = tx.Rollback()
		return Principal{}, fmt.Errorf("refresh session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return Principal{}, fmt.Errorf("commit session refresh: %w", err)
	}
	return principal, nil
}

func (s *Store) DeleteSession(ctx context.Context, token string) error {
	digest, ok := sessionDigest(token)
	if !ok {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", digest[:]); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *Store) ValidateCSRF(ctx context.Context, token, csrfToken string) error {
	tokenDigest, ok := sessionDigest(token)
	if !ok {
		return ErrInvalidSession
	}
	csrfDigest, ok := sessionDigest(csrfToken)
	if !ok {
		return ErrInvalidSession
	}
	var stored []byte
	if err := s.db.QueryRowContext(ctx, "SELECT csrf_hash FROM sessions WHERE token_hash = ?", tokenDigest[:]).Scan(&stored); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrInvalidSession
		}
		return fmt.Errorf("read CSRF digest: %w", err)
	}
	if len(stored) != sha256.Size || subtle.ConstantTimeCompare(stored, csrfDigest[:]) != 1 {
		return ErrInvalidSession
	}
	return nil
}

func sessionDigest(token string) ([sha256.Size]byte, bool) {
	var empty [sha256.Size]byte
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != sessionTokenBytes {
		return empty, false
	}
	return sha256.Sum256(raw), true
}
