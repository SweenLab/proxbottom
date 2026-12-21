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

type Manager struct {
	Store            hosts.Store
	ScheduleLocation *time.Location
}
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
	r, err := db.ExecContext(ctx, "INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) SELECT ?,?,?,?,'queued',? WHERE EXISTS(SELECT 1 FROM compose_overrides WHERE host_id=? AND project=? AND config=?) AND NOT EXISTS(SELECT 1 FROM update_jobs WHERE host_id=? AND status IN ('queued','running'))", hID, project, config, trigger, now, hID, project, config, hID)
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
	var c operationConfig
	if err == nil {
		err = json.Unmarshal([]byte(raw), &c)
	}
	if err == nil {
		var authErr error
		auth, authErr := m.Store.AuthMethod(h)
		if authErr != nil {
			err = authErr
		} else {
			progress := func(stage hosts.UpdateStage) {
				steps = startStep(steps, stage.Label, stage.Command, time.Now().Unix())
				_, _ = m.Store.DB.ExecContext(ctx, "UPDATE update_jobs SET message=?,steps=? WHERE id=?", stage.Label, encodeSteps(steps), id)
			}
			if c.Operation != nil {
				message = "Operation completed: " + c.Operation.Action
				err = hosts.Operate(ctx, h, auth, project, c.ComposeContext, *c.Operation, progress)
			} else {
				err = hosts.Update(ctx, h, auth, project, c.ComposeContext, progress)
			}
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
