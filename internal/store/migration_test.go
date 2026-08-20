package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestMigrateV2DatabaseToAttachmentSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version-2.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := `
		PRAGMA foreign_keys = ON;
		CREATE TABLE users (id TEXT PRIMARY KEY) STRICT;
		CREATE TABLE conversations (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE
		) STRICT;
		CREATE TABLE messages (
			id TEXT PRIMARY KEY,
			conversation_id TEXT NOT NULL REFERENCES conversations(id) ON DELETE CASCADE
		) STRICT;
		PRAGMA user_version = 2;
	`
	if _, err := db.Exec(legacy); err != nil {
		db.Close()
		t.Fatalf("create v2 fixture: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("upgrade v2 database: %v", err)
	}
	defer upgraded.Close()
	var version int
	if err := upgraded.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != 7 {
		t.Fatalf("schema version=%d want 7", version)
	}
	var tableName string
	if err := upgraded.db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='attachments'").Scan(&tableName); err != nil {
		t.Fatalf("attachments table missing after migration: %v", err)
	}
	if err := upgraded.db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='tasks'").Scan(&tableName); err != nil {
		t.Fatalf("tasks table missing after migration: %v", err)
	}
	for _, check := range []struct {
		table  string
		column string
	}{
		{table: "users", column: "department"},
		{table: "users", column: "nickname"},
		{table: "conversations", column: "agent_id"},
		{table: "tasks", column: "agent_id"},
	} {
		var count int
		if err := upgraded.db.QueryRow(
			"SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?",
			check.table, check.column,
		).Scan(&count); err != nil {
			t.Fatalf("inspect %s.%s: %v", check.table, check.column, err)
		}
		if count != 1 {
			t.Fatalf("missing migrated column %s.%s", check.table, check.column)
		}
	}
}

func TestMigrateV5DepartmentDefaultsPreserveExistingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version-5.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	legacy := `
		PRAGMA foreign_keys = ON;
		CREATE TABLE users (
			id TEXT PRIMARY KEY,
			username TEXT NOT NULL,
			password_hash TEXT NOT NULL,
			disabled INTEGER NOT NULL DEFAULT 0,
			auth_version INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		) STRICT;
		CREATE TABLE conversations (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id),
			title TEXT NOT NULL,
			openclaw_session_key TEXT NOT NULL UNIQUE,
			archived INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		) STRICT;
		CREATE TABLE tasks (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL REFERENCES users(id),
			title TEXT NOT NULL,
			prompt TEXT NOT NULL,
			status TEXT NOT NULL,
			progress TEXT NOT NULL DEFAULT '',
			result_text TEXT NOT NULL DEFAULT '',
			error_code TEXT NOT NULL DEFAULT '',
			error_message TEXT NOT NULL DEFAULT '',
			openclaw_session_key TEXT NOT NULL UNIQUE,
			retry_of_task_id TEXT,
			run_prompt TEXT NOT NULL DEFAULT '',
			attempt_count INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			queued_at INTEGER,
			started_at INTEGER,
			finished_at INTEGER
		) STRICT;
		INSERT INTO users VALUES ('usr_old', 'legacy.user', 'hash', 0, 1, 1, 1);
		INSERT INTO conversations VALUES ('cnv_old', 'usr_old', 'old', 'lan-chat:old', 0, 1, 1);
		INSERT INTO tasks VALUES ('tsk_old', 'usr_old', 'old', 'old', 'draft', '', '', '', '', 'lan-chat:old:task', NULL, '', 0, 1, 1, NULL, NULL, NULL);
		PRAGMA user_version = 5;
	`
	if _, err := db.Exec(legacy); err != nil {
		db.Close()
		t.Fatalf("create v5 fixture: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	upgraded, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("upgrade v5 database: %v", err)
	}
	defer upgraded.Close()

	var department, conversationAgent, taskAgent string
	if err := upgraded.db.QueryRow("SELECT department FROM users WHERE id = 'usr_old'").Scan(&department); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.db.QueryRow("SELECT agent_id FROM conversations WHERE id = 'cnv_old'").Scan(&conversationAgent); err != nil {
		t.Fatal(err)
	}
	if err := upgraded.db.QueryRow("SELECT agent_id FROM tasks WHERE id = 'tsk_old'").Scan(&taskAgent); err != nil {
		t.Fatal(err)
	}
	var nickname string
	if err := upgraded.db.QueryRow("SELECT nickname FROM users WHERE id = 'usr_old'").Scan(&nickname); err != nil {
		t.Fatal(err)
	}
	if nickname != "legacy.user" {
		t.Fatalf("nickname=%q want legacy.user", nickname)
	}
	if department != DepartmentMarket || conversationAgent != AgentMarket || taskAgent != AgentMarket {
		t.Fatalf("defaults department=%q conversation=%q task=%q", department, conversationAgent, taskAgent)
	}
}
