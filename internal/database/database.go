// Package database owns ProxBottom's local SQLite state and schema migrations.
package database

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schemaVersion = 7

// Open creates or opens the database and applies the supported schema.
// Future schema changes must be explicit, transactional migrations.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("open database file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close database file: %w", err)
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	// Keep connection-local PRAGMAs on a single connection and serialize writes.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := initialize(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func initialize(ctx context.Context, db *sql.DB) error {
	for _, statement := range []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA foreign_keys = ON",
		"PRAGMA journal_mode = WAL",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("configure SQLite: %w", err)
		}
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w", err)
	}
	defer tx.Rollback()

	var version int
	if err := tx.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	if version < 0 || version > schemaVersion {
		return fmt.Errorf("unsupported database schema version %d (expected at most %d)", version, schemaVersion)
	}
	if version == 0 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE app_meta (
				key TEXT PRIMARY KEY NOT NULL,
				value TEXT NOT NULL
			);
			INSERT INTO app_meta(key, value) VALUES ('schema_version', '1');
			PRAGMA user_version = 1;
		`); err != nil {
			return fmt.Errorf("initialize schema: %w", err)
		}
		version = 1
	}
	if version == 1 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE hosts (
				id TEXT PRIMARY KEY NOT NULL,
				name TEXT NOT NULL UNIQUE,
				address TEXT NOT NULL,
				port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
				username TEXT NOT NULL,
				fingerprint TEXT NOT NULL,
				auth TEXT NOT NULL CHECK(auth IN ('key', 'password')),
				UNIQUE(address, port, username)
			);
			CREATE TABLE compose_overrides (
				host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
				project TEXT NOT NULL,
				config TEXT NOT NULL,
				PRIMARY KEY(host_id, project)
			);
			UPDATE app_meta SET value='2' WHERE key='schema_version';
			PRAGMA user_version = 2;
		`); err != nil {
			return fmt.Errorf("migrate hosts schema: %w", err)
		}
	}

	if version <= 1 {
		version = 2
	}
	if version == 2 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE update_jobs (
				id INTEGER PRIMARY KEY,
				host_id TEXT NOT NULL REFERENCES hosts(id),
				project TEXT NOT NULL,
				config TEXT NOT NULL,
				trigger TEXT NOT NULL CHECK(trigger IN ('manual','scheduled')),
				status TEXT NOT NULL CHECK(status IN ('queued','running','success','failed','interrupted')),
				message TEXT NOT NULL DEFAULT '',
				created_at INTEGER NOT NULL,
				started_at INTEGER,
				finished_at INTEGER
			);
			CREATE UNIQUE INDEX one_active_stack_job ON update_jobs(host_id,project) WHERE status IN ('queued','running');
			CREATE TABLE schedules (
				host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
				project TEXT NOT NULL,
				interval_hours INTEGER NOT NULL CHECK(interval_hours BETWEEN 1 AND 720),
				next_at INTEGER NOT NULL,
				PRIMARY KEY(host_id,project)
			);
			UPDATE app_meta SET value='3' WHERE key='schema_version';
			PRAGMA user_version = 3;
		`); err != nil {
			return fmt.Errorf("migrate update jobs: %w", err)
		}
	}
	if version == 2 {
		version = 3
	}
	if version == 3 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE proxmox_hosts (
				id TEXT PRIMARY KEY NOT NULL,
				name TEXT NOT NULL UNIQUE,
				address TEXT NOT NULL,
				port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
				token_id TEXT NOT NULL,
				fingerprint TEXT NOT NULL,
				UNIQUE(address,port)
			);
			CREATE TABLE proxmox_lxc_links (
				pve_host_id TEXT NOT NULL REFERENCES proxmox_hosts(id) ON DELETE CASCADE,
				node TEXT NOT NULL,
				vmid INTEGER NOT NULL,
				ssh_host_id TEXT NOT NULL UNIQUE REFERENCES hosts(id) ON DELETE CASCADE,
				PRIMARY KEY(pve_host_id,node,vmid)
			);
			UPDATE app_meta SET value='4' WHERE key='schema_version';
			PRAGMA user_version=4;
		`); err != nil {
			return fmt.Errorf("migrate Proxmox hosts: %w", err)
		}
	}
	if version == 3 {
		version = 4
	}
	if version == 4 {
		if _, err := tx.ExecContext(ctx, `
			ALTER TABLE update_jobs ADD COLUMN steps TEXT NOT NULL DEFAULT '[]';
			UPDATE app_meta SET value='5' WHERE key='schema_version';
			PRAGMA user_version=5;
		`); err != nil {
			return fmt.Errorf("migrate update activity steps: %w", err)
		}
	}
	if version == 4 {
		version = 5
	}
	if version == 5 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE schedules_v6 (
				host_id TEXT NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
				project TEXT NOT NULL,
				interval_hours INTEGER NOT NULL DEFAULT 0,
				next_at INTEGER NOT NULL,
				calendar TEXT NOT NULL DEFAULT '',
				CHECK ((calendar='' AND interval_hours BETWEEN 1 AND 720) OR (calendar!='' AND interval_hours=0)),
				PRIMARY KEY(host_id,project)
			);
			INSERT INTO schedules_v6(host_id,project,interval_hours,next_at)
			SELECT host_id,project,interval_hours,next_at FROM schedules;
			DROP TABLE schedules;
			ALTER TABLE schedules_v6 RENAME TO schedules;
			UPDATE app_meta SET value='6' WHERE key='schema_version';
			PRAGMA user_version=6;
		`); err != nil {
			return fmt.Errorf("migrate calendar schedules: %w", err)
		}
	}
	if version <= 5 {
		version = 6
	}
	if version == 6 {
		if _, err := tx.ExecContext(ctx, `
			CREATE TABLE lxc_deletions (
				pve_host_id TEXT NOT NULL REFERENCES proxmox_hosts(id) ON DELETE RESTRICT,
				node TEXT NOT NULL, vmid INTEGER NOT NULL,
				ssh_host_id TEXT REFERENCES hosts(id) ON DELETE SET NULL,
				upid TEXT NOT NULL DEFAULT '',
				PRIMARY KEY(pve_host_id,node,vmid)
			);
			CREATE TRIGGER lxc_deletion_no_jobs BEFORE INSERT ON update_jobs
			WHEN EXISTS(SELECT 1 FROM lxc_deletions WHERE ssh_host_id=NEW.host_id)
			BEGIN SELECT RAISE(ABORT,'LXC deletion pending'); END;
			CREATE TRIGGER lxc_deletion_no_new_links BEFORE INSERT ON proxmox_lxc_links
			WHEN EXISTS(SELECT 1 FROM lxc_deletions d WHERE d.pve_host_id=NEW.pve_host_id AND d.node=NEW.node AND d.vmid=NEW.vmid)
			BEGIN SELECT RAISE(ABORT,'LXC deletion pending'); END;
			CREATE TRIGGER lxc_deletion_no_changed_links BEFORE UPDATE ON proxmox_lxc_links
			WHEN EXISTS(SELECT 1 FROM lxc_deletions d WHERE d.pve_host_id=OLD.pve_host_id AND d.node=OLD.node AND d.vmid=OLD.vmid)
			BEGIN SELECT RAISE(ABORT,'LXC deletion pending'); END;
			UPDATE app_meta SET value='7' WHERE key='schema_version';
			PRAGMA user_version=7;
		`); err != nil {
			return fmt.Errorf("migrate LXC deletion tracking: %w", err)
		}
	}
	return tx.Commit()
}

// Ready checks that SQLite is reachable and has the expected initialized schema.
func Ready(ctx context.Context, db *sql.DB) error {
	var v string
	if err := db.QueryRowContext(ctx,
		"SELECT value FROM app_meta WHERE key = 'schema_version'",
	).Scan(&v); err != nil {
		return err
	}
	if v != fmt.Sprint(schemaVersion) {
		return fmt.Errorf("unexpected database schema marker")
	}
	return nil
}
