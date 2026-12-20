package database

import (
	"context"
	"path/filepath"
	"testing"
)

func TestInitializeAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state", "proxbottom.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Ready(ctx, db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "INSERT INTO app_meta(key,value) VALUES ('test_key','persistent')"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var value string
	if err := db.QueryRowContext(ctx, "SELECT value FROM app_meta WHERE key='test_key'").Scan(&value); err != nil || value != "persistent" {
		t.Fatalf("data not retained: value=%q, error=%v", value, err)
	}
}

func TestRejectFutureSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "proxbottom.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if db, err := Open(ctx, path); err == nil {
		_ = db.Close()
		t.Fatal("expected future schema to be rejected")
	}
}

func TestMigrateV1PreservesData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "proxbottom.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `DROP TABLE proxmox_lxc_links; DROP TABLE proxmox_hosts; DROP TABLE schedules; DROP TABLE update_jobs; DROP TABLE compose_overrides; DROP TABLE hosts;
	UPDATE app_meta SET value='1' WHERE key='schema_version';
	INSERT INTO app_meta VALUES ('kept','yes');
	PRAGMA user_version=1;`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = Ready(ctx, db); err != nil {
		t.Fatal(err)
	}
	var value string
	if err = db.QueryRowContext(ctx, "SELECT value FROM app_meta WHERE key='kept'").Scan(&value); err != nil || value != "yes" {
		t.Fatal("v1 data lost")
	}
}
