package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

const schemaVersion = 7

//go:embed schema.sql
var schemaFS embed.FS

type Store struct {
	db *sql.DB
}

func Open(ctx context.Context, path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("database path is required")
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	db, err := sql.Open("sqlite", absPath)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite PRAGMAs are connection-local. A single connection keeps their
	// behavior deterministic and is sufficient for this small LAN service.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	store := &Store{db: db}
	if err := store.initialize(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := os.Chmod(absPath, 0o600); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("restrict database permissions: %w", err)
	}
	return store, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Ping(ctx context.Context) error {
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

func (s *Store) initialize(ctx context.Context) error {
	for _, statement := range []string{
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = FULL",
		"PRAGMA foreign_keys = ON",
		"PRAGMA busy_timeout = 5000",
	} {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("configure SQLite (%s): %w", statement, err)
		}
	}

	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version > schemaVersion {
		return fmt.Errorf("database schema version %d is newer than supported version %d", version, schemaVersion)
	}
	if version == schemaVersion {
		return nil
	}
	if version == 1 {
		if err := s.migrateV1ToV2(ctx); err != nil {
			return err
		}
		version = 2
	}
	if version == 2 {
		if err := s.migrateV2ToV3(ctx); err != nil {
			return err
		}
		version = 3
	}
	if version == 3 {
		if err := s.migrateV3ToV4(ctx); err != nil {
			return err
		}
		version = 4
	}
	if version == 4 {
		if err := s.migrateV4ToV5(ctx); err != nil {
			return err
		}
		version = 5
	}
	if version == 5 {
		if err := s.migrateV5ToV6(ctx); err != nil {
			return err
		}
		version = 6
	}
	if version == 6 {
		return s.migrateV6ToV7(ctx)
	}
	if version != 0 {
		return fmt.Errorf("database schema version %d has no migration path", version)
	}

	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("read embedded schema: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema transaction: %w", err)
	}
	if _, err := tx.ExecContext(ctx, string(schema)); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema: %w", err)
	}
	return nil
}

func (s *Store) migrateV6ToV7(ctx context.Context) error {
	const migration = `
		ALTER TABLE users ADD COLUMN nickname TEXT NOT NULL DEFAULT '';
		CREATE TABLE user_memories (
			user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			version INTEGER NOT NULL DEFAULT 0 CHECK (version >= 0),
			auto_enabled INTEGER NOT NULL DEFAULT 1 CHECK (auto_enabled IN (0, 1)),
			pending_turns INTEGER NOT NULL DEFAULT 0 CHECK (pending_turns >= 0),
			force_requested INTEGER NOT NULL DEFAULT 0 CHECK (force_requested IN (0, 1)),
			requested_at INTEGER,
			content_sha256 TEXT NOT NULL DEFAULT '' CHECK (content_sha256 = '' OR length(content_sha256) = 64),
			updated_at INTEGER,
			generated_at INTEGER
		) STRICT;
		CREATE INDEX user_memories_pending_idx
			ON user_memories(force_requested DESC, pending_turns DESC, requested_at);
		PRAGMA user_version = 7;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v6 to v7 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v6 to v7 migration: %w", err)
	}
	// Released schemas always have users.username. The guard also keeps the
	// historical minimal migration fixture upgradeable.
	var hasUsername int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'username'`).Scan(&hasUsername); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("inspect users table during v6 to v7 migration: %w", err)
	}
	if hasUsername == 1 {
		if _, err := tx.ExecContext(ctx, "UPDATE users SET nickname = username WHERE nickname = ''"); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("backfill user nicknames: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v6 to v7 migration: %w", err)
	}
	return nil
}

func (s *Store) migrateV5ToV6(ctx context.Context) error {
	const migration = `
		ALTER TABLE users ADD COLUMN department TEXT NOT NULL DEFAULT 'market'
			CHECK (department IN ('technology', 'business', 'market'));
		ALTER TABLE conversations ADD COLUMN agent_id TEXT NOT NULL DEFAULT 'lan-assistant'
			CHECK (agent_id IN ('lan-technology', 'lan-business', 'lan-assistant'));
		ALTER TABLE tasks ADD COLUMN agent_id TEXT NOT NULL DEFAULT 'lan-assistant'
			CHECK (agent_id IN ('lan-technology', 'lan-business', 'lan-assistant'));
		PRAGMA user_version = 6;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v5 to v6 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v5 to v6 migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v5 to v6 migration: %w", err)
	}
	return nil
}

func (s *Store) migrateV4ToV5(ctx context.Context) error {
	const migration = `
		ALTER TABLE tasks ADD COLUMN run_prompt TEXT NOT NULL DEFAULT '';
		ALTER TABLE tasks ADD COLUMN attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0);
		CREATE TABLE task_attempts (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL,
			sequence INTEGER NOT NULL CHECK (sequence > 0),
			prompt TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('completed', 'failed', 'cancelled', 'interrupted')),
			result_text TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			finished_at INTEGER NOT NULL,
			FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE,
			UNIQUE (task_id, sequence)
		) STRICT;
		CREATE INDEX task_attempts_task_sequence_idx ON task_attempts(task_id, sequence DESC);
		PRAGMA user_version = 5;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v4 to v5 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v4 to v5 migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v4 to v5 migration: %w", err)
	}
	return nil
}

func (s *Store) migrateV3ToV4(ctx context.Context) error {
	const migration = `
		CREATE TABLE tasks (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			title TEXT NOT NULL,
			prompt TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('draft', 'queued', 'running', 'completed', 'failed', 'cancelled', 'interrupted')),
			progress TEXT NOT NULL DEFAULT '',
			result_text TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			openclaw_session_key TEXT NOT NULL UNIQUE,
			retry_of_task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			queued_at INTEGER,
			started_at INTEGER,
			finished_at INTEGER
		) STRICT;
		CREATE UNIQUE INDEX tasks_id_user_idx ON tasks(id, user_id);
		CREATE INDEX tasks_user_updated_idx ON tasks(user_id, updated_at DESC, id);
		CREATE INDEX tasks_queue_idx ON tasks(status, queued_at, id);
		CREATE TABLE task_inputs (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL,
			display_name TEXT NOT NULL,
			extension TEXT NOT NULL,
			media_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
			sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
			relative_path TEXT NOT NULL UNIQUE,
			processing_mode TEXT NOT NULL CHECK (processing_mode IN ('direct', 'extractable', 'stored_only')),
			warning TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE
		) STRICT;
		CREATE INDEX task_inputs_task_created_idx ON task_inputs(task_id, created_at, id);
		CREATE INDEX task_inputs_user_idx ON task_inputs(user_id);
		CREATE TABLE task_outputs (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			task_id TEXT NOT NULL,
			display_name TEXT NOT NULL,
			extension TEXT NOT NULL,
			media_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
			sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
			relative_path TEXT NOT NULL UNIQUE,
			created_at INTEGER NOT NULL,
			FOREIGN KEY (task_id, user_id) REFERENCES tasks(id, user_id) ON DELETE CASCADE
		) STRICT;
		CREATE INDEX task_outputs_task_created_idx ON task_outputs(task_id, created_at, id);
		CREATE INDEX task_outputs_user_idx ON task_outputs(user_id);
		PRAGMA user_version = 4;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v3 to v4 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v3 to v4 migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v3 to v4 migration: %w", err)
	}
	return nil
}

func (s *Store) migrateV2ToV3(ctx context.Context) error {
	const migration = `
		CREATE UNIQUE INDEX conversations_id_user_idx ON conversations(id, user_id);
		CREATE TABLE attachments (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			conversation_id TEXT NOT NULL,
			message_id TEXT REFERENCES messages(id) ON DELETE SET NULL,
			display_name TEXT NOT NULL,
			extension TEXT NOT NULL,
			media_type TEXT NOT NULL,
			size_bytes INTEGER NOT NULL CHECK (size_bytes > 0),
			sha256 TEXT NOT NULL CHECK (length(sha256) = 64),
			relative_path TEXT NOT NULL UNIQUE,
			processing_mode TEXT NOT NULL CHECK (processing_mode IN ('direct', 'extractable', 'stored_only')),
			warning TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			attached_at INTEGER,
			FOREIGN KEY (conversation_id, user_id)
				REFERENCES conversations(id, user_id) ON DELETE CASCADE
		) STRICT;
		CREATE INDEX attachments_conversation_created_idx
			ON attachments(conversation_id, created_at, id);
		CREATE INDEX attachments_user_created_idx
			ON attachments(user_id, created_at, id);
		CREATE INDEX attachments_message_idx ON attachments(message_id);
		PRAGMA user_version = 3;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v2 to v3 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v2 to v3 migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v2 to v3 migration: %w", err)
	}
	return nil
}

func (s *Store) migrateV1ToV2(ctx context.Context) error {
	// Version 1 existed only during local development. Rebuilding the session
	// table intentionally revokes its sessions because they have no CSRF secret.
	const migration = `
		DROP TABLE sessions;
		CREATE TABLE sessions (
			token_hash BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
			csrf_hash BLOB NOT NULL CHECK (length(csrf_hash) = 32),
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			auth_version INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL,
			idle_expires_at INTEGER NOT NULL,
			absolute_expires_at INTEGER NOT NULL,
			CHECK (idle_expires_at <= absolute_expires_at)
		) STRICT;
		CREATE INDEX sessions_user_id_idx ON sessions(user_id);
		CREATE INDEX sessions_expiry_idx ON sessions(absolute_expires_at, idle_expires_at);
		CREATE TABLE audit_events (
			id TEXT PRIMARY KEY,
			occurred_at INTEGER NOT NULL,
			actor_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
			event_type TEXT NOT NULL,
			outcome TEXT NOT NULL CHECK (outcome IN ('success', 'failure')),
			client_ip TEXT NOT NULL DEFAULT '',
			resource_id TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			details TEXT NOT NULL DEFAULT ''
		) STRICT;
		CREATE INDEX audit_events_occurred_idx ON audit_events(occurred_at DESC);
		CREATE INDEX audit_events_actor_idx ON audit_events(actor_user_id, occurred_at DESC);
		PRAGMA user_version = 2;
	`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin v1 to v2 migration: %w", err)
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("apply v1 to v2 migration: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit v1 to v2 migration: %w", err)
	}
	return nil
}

func newID(prefix string) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate %s id: %w", prefix, err)
	}
	return prefix + "_" + base64.RawURLEncoding.EncodeToString(random), nil
}
