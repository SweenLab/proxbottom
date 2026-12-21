package manager

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/SweenLab/proxbottom/internal/hosts"
)

type operationConfig struct {
	hosts.ComposeContext
	Operation *hosts.Operation `json:"operation,omitempty"`
}

func (m Manager) QueueOperation(ctx context.Context, h hosts.Host, project string, op hosts.Operation) (int64, error) {
	if err := op.Validate(); err != nil {
		return 0, err
	}
	cfg := operationConfig{Operation: &op}
	var expected []byte
	if op.Maintenance() {
		project = hosts.MaintenanceProject
	} else {
		c, err := m.approved(ctx, h, project)
		if err != nil {
			return 0, err
		}
		cfg.ComposeContext = c
		expected, err = json.Marshal(c)
		if err != nil {
			return 0, err
		}
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return 0, err
	}
	tx, err := m.Store.DB.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM hosts WHERE id=?", h.ID).Scan(&exists); err != nil || exists != 1 {
		return 0, errors.New("host connection removed")
	}
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM update_jobs WHERE host_id=? AND status IN ('queued','running')", h.ID).Scan(&exists); err != nil || exists != 0 {
		return 0, errors.New("wait for active host operations to finish")
	}
	if !op.Maintenance() {
		var stored string
		if err := tx.QueryRowContext(ctx, "SELECT config FROM compose_overrides WHERE host_id=? AND project=?", h.ID, project).Scan(&stored); err != nil || stored != string(expected) {
			return 0, errors.New("Compose configuration changed; try again")
		}
	}
	if op.Action == "down" || op.Action == "stop" || op.Maintenance() {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM schedules WHERE host_id=? AND (? OR project=?)", h.ID, op.Maintenance(), project).Scan(&exists); err != nil || exists != 0 {
			return 0, errors.New("disable relevant automatic updates before stopping services or performing maintenance")
		}
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO update_jobs(host_id,project,config,trigger,status,message,created_at) VALUES(?,?,?,'manual','queued',?,?)", h.ID, project, string(raw), "Queued: "+op.Action, time.Now().Unix())
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}
