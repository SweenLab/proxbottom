package server

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/hosts"
)

func TestSaveGuard(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := hosts.Host{ID: "fixture"}
	if _, err := db.Exec("INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES ('fixture','fixture','127.0.0.1',22,'test','pin','key')"); err != nil {
		t.Fatal(err)
	}
	c := hosts.ComposeContext{Source: "discovered", WorkingDir: "/opt/demo", ConfigFiles: []string{"/opt/demo/compose.yaml"}}
	check := func(want bool) {
		t.Helper()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		err = saveGuard(ctx, tx, h, "demo", c)
		if (err == nil) != want {
			t.Fatalf("guard want=%v, error=%v", want, err)
		}
	}
	check(true)
	if _, err := db.Exec("INSERT INTO schedules(host_id,project,interval_hours,next_at) VALUES ('fixture','other',24,1)"); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := db.Exec("DELETE FROM schedules"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) VALUES ('fixture','other','{}','manual','queued',1)"); err != nil {
		t.Fatal(err)
	}
	check(false)
	if _, err := db.Exec("DELETE FROM update_jobs"); err != nil {
		t.Fatal(err)
	}
	s := hosts.Store{DB: db}
	if err := s.SetOverride(ctx, h, "demo", c); err != nil {
		t.Fatal(err)
	}
	check(false)
	c.Source = "manual"
	check(true)
}
