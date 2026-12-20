// Package manager persists and executes deliberately configured stack updates.
package manager

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"time"
)

type Manager struct{ Store hosts.Store }
type Job struct {
	ID       int64     `json:"id"`
	Host     string    `json:"host"`
	Project  string    `json:"project"`
	Trigger  string    `json:"trigger"`
	Status   string    `json:"status"`
	Message  string    `json:"message"`
	Created  int64     `json:"created_at"`
	Started  *int64    `json:"started_at"`
	Finished *int64    `json:"finished_at"`
	Steps    []JobStep `json:"steps"`
}

// JobStep records actual execution stages, not raw SSH/Compose output.
type JobStep struct {
	Label    string `json:"label"`
	Command  string `json:"command,omitempty"`
	Status   string `json:"status"`
	Started  int64  `json:"started_at"`
	Finished *int64 `json:"finished_at"`
}

func startStep(steps []JobStep, label, command string, at int64) []JobStep {
	finishStep(steps, "success", at)
	return append(steps, JobStep{Label: label, Command: command, Status: "running", Started: at})
}

func finishStep(steps []JobStep, status string, at int64) {
	if len(steps) > 0 && steps[len(steps)-1].Status == "running" {
		last := &steps[len(steps)-1]
		last.Status, last.Finished = status, &at
	}
}

// The bounded list consists only of fixed strings and timestamps.
func encodeSteps(steps []JobStep) string {
	raw, _ := json.Marshal(steps)
	return string(raw)
}

type Schedule struct {
	Host    string `json:"host"`
	Project string `json:"project"`
	Hours   int    `json:"interval_hours"`
	Next    int64  `json:"next_at"`
}

func (m Manager) approved(ctx context.Context, h hosts.Host, project string) (hosts.ComposeContext, error) {
	entries, err := m.Store.Overrides(ctx, h)
	if err != nil {
		return hosts.ComposeContext{}, err
	}
	c, ok := entries[project]
	if !ok || !c.Valid() || !c.EnvContextKnown || c.Source != "manual" {
		return c, errors.New("confirm the Compose files, working directory, environment and profiles first")
	}
	return c, nil
}
func enqueue(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, hID, project, config, trigger string, now int64) (int64, error) {
	r, err := db.ExecContext(ctx, "INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) SELECT ?,?,?,?,'queued',? WHERE EXISTS(SELECT 1 FROM compose_overrides WHERE host_id=? AND project=? AND config=?)", hID, project, config, trigger, now, hID, project, config)
	if err != nil {
		return 0, errors.New("could not queue update; another update may already be pending")
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return 0, errors.New("Compose context changed; review it and retry")
	}
	return r.LastInsertId()
}
func (m Manager) Queue(ctx context.Context, h hosts.Host, project string) (int64, error) {
	c, err := m.approved(ctx, h, project)
	if err != nil {
		return 0, err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return 0, err
	}
	return enqueue(ctx, m.Store.DB, h.ID, project, string(raw), "manual", time.Now().Unix())
}
func (m Manager) SetSchedule(ctx context.Context, h hosts.Host, project string, hours int) error {
	if hours == 0 {
		_, err := m.Store.DB.ExecContext(ctx, "DELETE FROM schedules WHERE host_id=? AND project=?", h.ID, project)
		return err
	}
	if hours < 1 || hours > 720 {
		return errors.New("interval must be 1–720 hours")
	}
	c, err := m.approved(ctx, h, project)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	r, err := m.Store.DB.ExecContext(ctx, "INSERT INTO schedules(host_id,project,interval_hours,next_at) SELECT ?,?,?,? WHERE EXISTS(SELECT 1 FROM compose_overrides WHERE host_id=? AND project=? AND config=?) ON CONFLICT(host_id,project) DO UPDATE SET interval_hours=excluded.interval_hours,next_at=excluded.next_at", h.ID, project, hours, time.Now().Add(time.Duration(hours)*time.Hour).Unix(), h.ID, project, string(raw))
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.New("Compose context changed; review it and retry")
	}
	return nil
}
func (m Manager) Schedules(ctx context.Context) ([]Schedule, error) {
	rows, err := m.Store.DB.QueryContext(ctx, "SELECT h.name,s.project,s.interval_hours,s.next_at FROM schedules s JOIN hosts h ON h.id=s.host_id ORDER BY h.name,s.project")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var s Schedule
		if err := rows.Scan(&s.Host, &s.Project, &s.Hours, &s.Next); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}
func (m Manager) Jobs(ctx context.Context) ([]Job, error) {
	rows, err := m.Store.DB.QueryContext(ctx, "SELECT j.id,h.name,j.project,j.trigger,j.status,j.message,j.created_at,j.started_at,j.finished_at,j.steps FROM update_jobs j JOIN hosts h ON h.id=j.host_id ORDER BY j.id DESC LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Job{}
	for rows.Next() {
		var j Job
		var steps string
		if err := rows.Scan(&j.ID, &j.Host, &j.Project, &j.Trigger, &j.Status, &j.Message, &j.Created, &j.Started, &j.Finished, &steps); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(steps), &j.Steps); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// On restart do not silently rerun operations that may have partially applied.
func (m Manager) Recover(ctx context.Context) error {
	now := time.Now().Unix()
	_, err := m.Store.DB.ExecContext(ctx, `UPDATE update_jobs SET status='interrupted',message='ProxBottom restarted; inspect the target before retrying',finished_at=?,
		steps=CASE WHEN json_extract(steps,'$[#-1].status')='running'
		THEN json_set(steps,'$[#-1].status','interrupted','$[#-1].finished_at',?) ELSE steps END
		WHERE status='running'`, now, now)
	return err
}

// tickSchedules is transactional: enqueue at most once per elapsed interval;
// no catch-up burst after downtime. Invalid config disables the schedule.
func (m Manager) tickSchedules(ctx context.Context, now int64) error {
	tx, err := m.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT s.host_id,s.project,s.interval_hours,COALESCE(o.config,'') FROM schedules s LEFT JOIN compose_overrides o ON o.host_id=s.host_id AND o.project=s.project WHERE s.next_at<=?", now)
	if err != nil {
		return err
	}
	type due struct {
		id, project, raw string
		hours            int
	}
	var all []due
	for rows.Next() {
		var s due
		if err := rows.Scan(&s.id, &s.project, &s.hours, &s.raw); err != nil {
			rows.Close()
			return err
		}
		all = append(all, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, s := range all {
		var c hosts.ComposeContext
		if json.Unmarshal([]byte(s.raw), &c) != nil || !c.Valid() || !c.EnvContextKnown || c.Source != "manual" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM schedules WHERE host_id=? AND project=?", s.id, s.project); err != nil {
				return err
			}
			continue
		}
		// If an update is already pending, skip this interval, rather than stack requests.
		_, err := tx.ExecContext(ctx, `INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at)
    SELECT ?,?,?,'scheduled','queued',? WHERE NOT EXISTS(SELECT 1 FROM update_jobs WHERE host_id=? AND project=? AND status IN ('queued','running'))`, s.id, s.project, s.raw, now, s.id, s.project)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE schedules SET next_at=? WHERE host_id=? AND project=?", now+int64(s.hours)*3600, s.id, s.project); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (m Manager) runNext(ctx context.Context) error {
	var id int64
	var hostID, project, raw string
	err := m.Store.DB.QueryRowContext(ctx, "SELECT id,host_id,project,config FROM update_jobs WHERE status='queued' ORDER BY id LIMIT 1").Scan(&id, &hostID, &project, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	started := time.Now().Unix()
	steps := startStep(nil, "Connecting to host", "", started)
	r, err := m.Store.DB.ExecContext(ctx, "UPDATE update_jobs SET status='running',started_at=?,message='Connecting',steps=? WHERE id=? AND status='queued'", started, encodeSteps(steps), id)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil || n != 1 {
		return err
	}
	status, message := "success", "Update completed"
	h, err := m.Store.ByID(ctx, hostID)
	var c hosts.ComposeContext
	if err == nil {
		err = json.Unmarshal([]byte(raw), &c)
	}
	if err == nil {
		var authErr error
		auth, authErr := m.Store.AuthMethod(h)
		if authErr != nil {
			err = authErr
		} else {
			err = hosts.Update(ctx, h, auth, project, c, func(stage hosts.UpdateStage) {
				steps = startStep(steps, stage.Label, stage.Command, time.Now().Unix())
				_, _ = m.Store.DB.ExecContext(ctx, "UPDATE update_jobs SET message=?,steps=? WHERE id=?", stage.Label, encodeSteps(steps), id)
			})
		}
	}
	if err != nil {
		status, message = "failed", err.Error()
	}
	if ctx.Err() != nil {
		status, message = "interrupted", "ProxBottom stopped; remote outcome may be uncertain"
	}
	finish, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ended := time.Now().Unix()
	finishStep(steps, status, ended)
	_, err = m.Store.DB.ExecContext(finish, "UPDATE update_jobs SET status=?,message=?,finished_at=?,steps=? WHERE id=?", status, message, ended, encodeSteps(steps), id)
	return err
}

// Run uses one worker to avoid concurrent stack mutations. All jobs are opt-in.
func (m Manager) Run(ctx context.Context, logError func(error)) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		if err := m.tickSchedules(ctx, time.Now().Unix()); err != nil {
			logError(err)
		}
		if err := m.runNext(ctx); err != nil {
			logError(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
