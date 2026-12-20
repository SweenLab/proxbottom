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

func TestMigrateV4PreservesActivity(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "proxbottom.db")
	db, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `
 ALTER TABLE update_jobs DROP COLUMN steps;
 UPDATE app_meta SET value='4' WHERE key='schema_version';
 PRAGMA user_version=4;
 INSERT INTO hosts VALUES ('fixture','fixture','127.0.0.1',22,'tester','fingerprint','password');
 INSERT INTO update_jobs(host_id,project,config,trigger,status,message,created_at,started_at,finished_at)
 VALUES ('fixture','demo','{}','manual','success','Update completed',10,11,12);
 `)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = Ready(ctx, db); err != nil {
		t.Fatal(err)
	}
	var steps, message, status string
	if err = db.QueryRowContext(ctx, "SELECT steps,message,status FROM update_jobs").Scan(&steps, &message, &status); err != nil || steps != "[]" || message != "Update completed" || status != "success" {
		t.Fatalf("previous job lost: %q %q %q %v", steps, message, status, err)
	}
}
