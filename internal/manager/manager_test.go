package manager

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"golang.org/x/crypto/ssh"
	"path/filepath"
	"testing"
	"time"
)

func TestScheduleAndQueue(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := Manager{Store: hosts.Store{DB: db, DataDir: dir}}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	h := hosts.Host{Name: "fixture", Address: "127.0.0.1", Port: 22, Username: "tester", Auth: "password", Fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	if _, err = m.Store.Add(ctx, h, []byte("fixture-only")); err != nil {
		t.Fatal(err)
	}
	h, err = m.Store.Get(ctx, h.Name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Queue(ctx, h, "demo"); err == nil {
		t.Fatal("unconfirmed context accepted")
	}
	c := hosts.ComposeContext{WorkingDir: "/opt/demo", ConfigFiles: []string{"/opt/demo/compose.yaml"}, EnvContextKnown: true}
	if err = m.Store.SetOverride(ctx, h, "demo", c); err != nil {
		t.Fatal(err)
	}
	rule := CalendarRule{Mode: "daily", Times: []string{"12:00"}, Timezone: "UTC"}
	want, err := rule.nextAfter(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = m.SetSchedule(ctx, h, "demo", &rule); err != nil {
		t.Fatal(err)
	}
	schedules, err := m.Schedules(ctx)
	if err != nil || len(schedules) != 1 || schedules[0].Next != want.Unix() || schedules[0].Mode != "daily" || schedules[0].Timezone != "UTC" {
		t.Fatalf("bad schedule: %+v %v", schedules, err)
	}
	if _, err = m.Queue(ctx, h, "demo"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Queue(ctx, h, "demo"); err == nil {
		t.Fatal("duplicate job accepted")
	}
	if err = m.Store.SetOverride(ctx, h, "demo", c); err == nil {
		t.Fatal("editing active job allowed")
	}
	// A due schedule must not queue a duplicate update.
	future := schedules[0].Next + 3600
	if err = m.tickSchedules(ctx, future); err != nil {
		t.Fatal(err)
	}
	jobs, err := m.Jobs(ctx)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("duplicate scheduled job: %+v %v", jobs, err)
	}
	steps := startStep(nil, "Connecting to host", "", 10)
	steps = startStep(steps, "Pulling images", "docker compose pull --policy always", 12)
	if _, err = db.Exec("UPDATE update_jobs SET status='running',steps=?", encodeSteps(steps)); err != nil {
		t.Fatal(err)
	}
	if err = m.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	jobs, err = m.Jobs(ctx)
	if err != nil || jobs[0].Status != "interrupted" {
		t.Fatalf("recovery failed: %+v %v", jobs, err)
	}
	if len(jobs[0].Steps) != 2 || jobs[0].Steps[0].Status != "success" || jobs[0].Steps[0].Finished == nil || *jobs[0].Steps[0].Finished != 12 || jobs[0].Steps[1].Status != "interrupted" || jobs[0].Steps[1].Finished == nil {
		t.Fatalf("incorrect recovered steps: %+v", jobs[0].Steps)
	}
	if err = m.tickSchedules(ctx, future+86400); err != nil {
		t.Fatal(err)
	}
	jobs, err = m.Jobs(ctx)
	if err != nil || len(jobs) != 2 || jobs[0].Trigger != "scheduled" {
		t.Fatalf("scheduled update missing: %+v %v", jobs, err)
	}
	if _, err = db.Exec("UPDATE update_jobs SET status='success' WHERE status='queued'"); err != nil {
		t.Fatal(err)
	}
	if err = m.Store.SetOverride(ctx, h, "demo", c); err != nil {
		t.Fatal(err)
	}
	schedules, err = m.Schedules(ctx)
	if err != nil || len(schedules) != 0 {
		t.Fatalf("context edit didn't disable schedule: %+v %v", schedules, err)
	}
	// Existing interval schedules keep their cadence.
	if _, err = db.Exec("INSERT INTO schedules(host_id,project,interval_hours,next_at) VALUES (?,?,?,?)", h.ID, "demo", 6, future); err != nil {
		t.Fatal(err)
	}
	schedules, err = m.Schedules(ctx)
	if err != nil || len(schedules) != 1 || schedules[0].Mode != "interval" || schedules[0].Hours != 6 || schedules[0].Next != future {
		t.Fatalf("legacy schedule changed: %+v %v", schedules, err)
	}
	if err = m.tickSchedules(ctx, future); err != nil {
		t.Fatal(err)
	}
	schedules, err = m.Schedules(ctx)
	if err != nil || len(schedules) != 1 || schedules[0].Next != future+6*3600 {
		t.Fatalf("legacy interval not advanced: %+v %v", schedules, err)
	}
	if err = m.SetSchedule(ctx, h, "demo", nil); err != nil {
		t.Fatal(err)
	}
	schedules, err = m.Schedules(ctx)
	if err != nil || len(schedules) != 0 {
		t.Fatalf("schedule not disabled: %+v %v", schedules, err)
	}
	if _, err = db.Exec("UPDATE update_jobs SET status='success' WHERE status='queued'"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.QueueOperation(ctx, h, "demo", hosts.Operation{Action: "restart"}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.QueueOperation(ctx, h, "", hosts.Operation{Action: "os-update"}); err == nil {
		t.Fatal("overlapping maintenance accepted")
	}
	if _, err = db.Exec("UPDATE update_jobs SET status='success' WHERE status='queued'"); err != nil {
		t.Fatal(err)
	}
	if err = m.SetSchedule(ctx, h, "demo", &rule); err != nil {
		t.Fatal(err)
	}
	if _, err = m.QueueOperation(ctx, h, "demo", hosts.Operation{Action: "down"}); err == nil {
		t.Fatal("scheduled project allowed to stop")
	}
	if _, err = m.QueueOperation(ctx, h, "", hosts.Operation{Action: "os-update"}); err == nil {
		t.Fatal("scheduled host allowed maintenance")
	}
	if err = m.SetSchedule(ctx, h, "demo", nil); err != nil {
		t.Fatal(err)
	}
	if _, err = m.QueueOperation(ctx, h, "", hosts.Operation{Action: "os-update"}); err != nil {
		t.Fatal(err)
	}
	jobs, err = m.Jobs(ctx)
	if err != nil || jobs[0].Project != hosts.MaintenanceProject {
		t.Fatalf("maintenance not queued %+v %v", jobs, err)
	}

}
