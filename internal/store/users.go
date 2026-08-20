package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,31}$`)

var (
	ErrInvalidUsername   = errors.New("username must be 3-32 ASCII characters: a-z, 0-9, dot, underscore, or hyphen")
	ErrInvalidNickname   = errors.New("nickname must be 1-32 characters and cannot contain control characters")
	ErrInvalidDepartment = errors.New("department must be technology, business, or market")
	ErrUserExists        = errors.New("username already exists")
	ErrUserNotFound      = errors.New("user not found")
	ErrUserDisabled      = errors.New("user is disabled")
)

const (
	DepartmentTechnology = "technology"
	DepartmentBusiness   = "business"
	DepartmentMarket     = "market"

	AgentTechnology = "lan-technology"
	AgentBusiness   = "lan-business"
	AgentMarket     = "lan-assistant"
)

type User struct {
	ID          string
	Username    string
	Nickname    string
	Department  string
	Disabled    bool
	AuthVersion int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type UserCredentials struct {
	User
	PasswordHash string `json:"-"`
}

func NormalizeUsername(username string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(username))
	if !usernamePattern.MatchString(normalized) {
		return "", ErrInvalidUsername
	}
	return normalized, nil
}

func NormalizeNickname(nickname string) (string, error) {
	normalized := strings.TrimSpace(nickname)
	count := utf8.RuneCountInString(normalized)
	if count < 1 || count > 32 {
		return "", ErrInvalidNickname
	}
	for _, character := range normalized {
		if unicode.IsControl(character) {
			return "", ErrInvalidNickname
		}
	}
	return normalized, nil
}

func NormalizeDepartment(department string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(department))
	switch normalized {
	case DepartmentTechnology, DepartmentBusiness, DepartmentMarket:
		return normalized, nil
	default:
		return "", ErrInvalidDepartment
	}
}

func AgentIDForDepartment(department string) (string, error) {
	switch department {
	case DepartmentTechnology:
		return AgentTechnology, nil
	case DepartmentBusiness:
		return AgentBusiness, nil
	case DepartmentMarket:
		return AgentMarket, nil
	default:
		return "", ErrInvalidDepartment
	}
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash string, now time.Time) (User, error) {
	return s.CreateUserWithNickname(ctx, username, username, passwordHash, now)
}

func (s *Store) CreateUserForDepartment(ctx context.Context, username, passwordHash, department string, now time.Time) (User, error) {
	return s.CreateUserForDepartmentWithNickname(ctx, username, username, passwordHash, department, now)
}

func (s *Store) CreateUserWithNickname(ctx context.Context, username, nickname, passwordHash string, now time.Time) (User, error) {
	return s.CreateUserForDepartmentWithNickname(ctx, username, nickname, passwordHash, DepartmentMarket, now)
}

func (s *Store) CreateUserForDepartmentWithNickname(ctx context.Context, username, nickname, passwordHash, department string, now time.Time) (User, error) {
	normalized, err := NormalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	nickname, err = NormalizeNickname(nickname)
	if err != nil {
		return User{}, err
	}
	department, err = NormalizeDepartment(department)
	if err != nil {
		return User{}, err
	}
	if passwordHash == "" {
		return User{}, errors.New("password hash is required")
	}
	id, err := newID("usr")
	if err != nil {
		return User{}, err
	}
	now = now.UTC()
	stamp := now.UnixMilli()

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, nickname, password_hash, department, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, id, normalized, nickname, passwordHash, department, stamp, stamp)
	if err != nil {
		if isUniqueConstraint(err) {
			return User{}, ErrUserExists
		}
		return User{}, fmt.Errorf("create user: %w", err)
	}
	return User{ID: id, Username: normalized, Nickname: nickname, Department: department, AuthVersion: 1, CreatedAt: now, UpdatedAt: now}, nil
}

func (s *Store) UserCredentialsByUsername(ctx context.Context, username string) (UserCredentials, error) {
	normalized, err := NormalizeUsername(username)
	if err != nil {
		return UserCredentials{}, err
	}
	var credentials UserCredentials
	var disabled int
	var createdAt, updatedAt int64
	err = s.db.QueryRowContext(ctx, `
		SELECT id, username, nickname, password_hash, department, disabled, auth_version, created_at, updated_at
		FROM users WHERE username = ?`, normalized).Scan(
		&credentials.ID,
		&credentials.Username,
		&credentials.Nickname,
		&credentials.PasswordHash,
		&credentials.Department,
		&disabled,
		&credentials.AuthVersion,
		&createdAt,
		&updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return UserCredentials{}, ErrUserNotFound
	}
	if err != nil {
		return UserCredentials{}, fmt.Errorf("find user: %w", err)
	}
	credentials.Disabled = disabled == 1
	credentials.CreatedAt = time.UnixMilli(createdAt).UTC()
	credentials.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return credentials, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, username, nickname, department, disabled, auth_version, created_at, updated_at
		FROM users
		ORDER BY created_at, username`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := make([]User, 0)
	for rows.Next() {
		var user User
		var disabled int
		var createdAt, updatedAt int64
		if err := rows.Scan(
			&user.ID,
			&user.Username,
			&user.Nickname,
			&user.Department,
			&disabled,
			&user.AuthVersion,
			&createdAt,
			&updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		user.Disabled = disabled == 1
		user.CreatedAt = time.UnixMilli(createdAt).UTC()
		user.UpdatedAt = time.UnixMilli(updatedAt).UTC()
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return users, nil
}

// SetUserNickname updates display metadata only. It intentionally preserves
// auth_version and active sessions because the stable user ID is unchanged.
func (s *Store) SetUserNickname(ctx context.Context, userID, nickname string, now time.Time) error {
	nickname, err := NormalizeNickname(nickname)
	if err != nil {
		return err
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE users SET nickname = ?, updated_at = ? WHERE id = ?`,
		nickname, now.UTC().UnixMilli(), userID)
	if err != nil {
		return fmt.Errorf("update user nickname: %w", err)
	}
	return requireAffectedUser(result)
}

// DeleteUser permanently removes one user. Foreign-key cascades remove the
// user's sessions, conversations, messages, attachments, tasks and task
// records in the same SQLite transaction. Physical files are removed by the
// attachment manager after this transaction commits.
func (s *Store) DeleteUser(ctx context.Context, userID string) error {
	if strings.TrimSpace(userID) == "" {
		return ErrUserNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin user deletion transaction: %w", err)
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM users WHERE id = ?", userID)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("delete user: %w", err)
	}
	if err := requireAffectedUser(result); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit user deletion: %w", err)
	}
	return nil
}

// UpdateUserCredentials changes the login name and password for the existing
// user ID. User-owned data remains linked to that unchanged ID.
func (s *Store) UpdateUserCredentials(
	ctx context.Context,
	userID string,
	username string,
	passwordHash string,
	now time.Time,
) error {
	normalized, err := NormalizeUsername(username)
	if err != nil {
		return err
	}
	if passwordHash == "" {
		return errors.New("password hash is required")
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin user credentials update transaction: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET username = ?, password_hash = ?, auth_version = auth_version + 1, updated_at = ?
		WHERE id = ?`,
		normalized, passwordHash, now.UTC().UnixMilli(), userID,
	)
	if err != nil {
		_ = tx.Rollback()
		if isUniqueConstraint(err) {
			return ErrUserExists
		}
		return fmt.Errorf("update user credentials: %w", err)
	}
	if err := requireAffectedUser(result); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit user credentials update: %w", err)
	}
	return nil
}

func (s *Store) SetUserDepartment(ctx context.Context, userID, department string, now time.Time) error {
	department, err := NormalizeDepartment(department)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin department change transaction: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET department = ?, auth_version = auth_version + 1, updated_at = ?
		WHERE id = ?`, department, now.UTC().UnixMilli(), userID)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("change user department: %w", err)
	}
	if err := requireAffectedUser(result); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit department change: %w", err)
	}
	return nil
}

func (s *Store) SetUserDisabled(ctx context.Context, userID string, disabled bool, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin disable user transaction: %w", err)
	}
	disabledValue := 0
	if disabled {
		disabledValue = 1
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET disabled = ?, auth_version = auth_version + 1, updated_at = ?
		WHERE id = ?`, disabledValue, now.UTC().UnixMilli(), userID)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("update user disabled state: %w", err)
	}
	if err := requireAffectedUser(result); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit user disabled state: %w", err)
	}
	return nil
}

func (s *Store) ChangePasswordHash(ctx context.Context, userID, passwordHash string, now time.Time) error {
	if passwordHash == "" {
		return errors.New("password hash is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password change transaction: %w", err)
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE users
		SET password_hash = ?, auth_version = auth_version + 1, updated_at = ?
		WHERE id = ?`, passwordHash, now.UTC().UnixMilli(), userID)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("change password: %w", err)
	}
	if err := requireAffectedUser(result); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password change: %w", err)
	}
	return nil
}

func requireAffectedUser(result sql.Result) error {
	count, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read affected rows: %w", err)
	}
	if count == 0 {
		return ErrUserNotFound
	}
	return nil
}

func isUniqueConstraint(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "unique constraint failed")
}
