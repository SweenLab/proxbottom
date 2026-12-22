package hosts

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/SweenLab/proxbottom/internal/proxmox"
)

// LXCDeletion reserves the exact enrollment, not a reusable hostname or VMID.
// Its row blocks new scheduled and manual jobs until Proxmox reports completion.
type LXCDeletion struct {
	PVEID, Name, Node, UPID string
	VMID                    int
}

func (s Store) BeginLXCDeletion(ctx context.Context, name, node string, vmid int) (LXCDeletion, error) {
	id, _, err := s.pveByName(ctx, name)
	d := LXCDeletion{PVEID: id, Name: name, Node: node, VMID: vmid}
	if err != nil {
		return d, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return d, err
	}
	defer tx.Rollback()
	var host sql.NullString
	err = tx.QueryRowContext(ctx, "SELECT ssh_host_id FROM proxmox_lxc_links WHERE pve_host_id=? AND node=? AND vmid=?", id, node, vmid).Scan(&host)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return d, err
	}
	if host.Valid {
		var active int
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM update_jobs WHERE host_id=? AND status IN ('queued','running'))", host.String).Scan(&active); err != nil {
			return d, err
		}
		if active != 0 {
			return d, errors.New("Wait for queued or running Docker operations to finish before deleting the LXC.")
		}
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO lxc_deletions(pve_host_id,node,vmid,ssh_host_id) VALUES(?,?,?,?)", id, node, vmid, host); err != nil {
		return d, errors.New("An LXC deletion is already pending or the connection changed")
	}
	return d, tx.Commit()
}

func (s Store) CancelLXCDeletion(ctx context.Context, d LXCDeletion) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM lxc_deletions WHERE pve_host_id=? AND node=? AND vmid=? AND upid=''", d.PVEID, d.Node, d.VMID)
	return err
}

func (s Store) SaveLXCDeletionTask(ctx context.Context, d LXCDeletion, upid string) error {
	r, err := s.DB.ExecContext(ctx, "UPDATE lxc_deletions SET upid=? WHERE pve_host_id=? AND node=? AND vmid=? AND upid=''", upid, d.PVEID, d.Node, d.VMID)
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n != 1 {
		return errors.New("could not record deletion task")
	}
	return nil
}

// FinishLXCDeletion is idempotent and only removes the captured enrollment after
// a confirmed successful task. Failure releases the reservation without removing data.
func (s Store) FinishLXCDeletion(ctx context.Context, name, node, upid string, status proxmox.Task) error {
	if status.Status != "stopped" || status.ExitStatus == "" {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var d LXCDeletion
	var host sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT d.pve_host_id,d.vmid,d.ssh_host_id FROM lxc_deletions d JOIN proxmox_hosts p ON p.id=d.pve_host_id
	WHERE p.name=? AND d.node=? AND d.upid=? AND d.upid!=''`, name, node, upid).Scan(&d.PVEID, &d.VMID, &host)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if status.ExitStatus == "OK" && host.Valid {
		if !keyIDPattern.MatchString(host.String) {
			return errors.New("invalid linked Docker enrollment")
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM update_jobs WHERE host_id=?", host.String); err != nil {
			return err
		}
		// Foreign keys remove schedules, overrides and the link. No remote SSH action.
		if _, err = tx.ExecContext(ctx, "DELETE FROM hosts WHERE id=?", host.String); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM lxc_deletions WHERE pve_host_id=? AND node=? AND vmid=? AND upid=?", d.PVEID, node, d.VMID, upid); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if status.ExitStatus == "OK" && host.Valid {
		_ = os.Remove(filepath.Join(s.DataDir, "ssh", host.String+".enc"))
	}
	return nil
}

// Track with the authorized submitting client so a manual token that cannot see
// a temporary administrator's tasks can still complete cleanup.
func (s Store) TrackLXCDeletion(ctx context.Context, d LXCDeletion, client *proxmox.Client) {
	for ctx.Err() == nil {
		status, err := client.Task(ctx, d.Node, d.UPID)
		if err == nil && status.Status == "stopped" && status.ExitStatus != "" {
			if s.FinishLXCDeletion(ctx, d.Name, d.Node, d.UPID, status) == nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// Reconcile pending tasks after restarts even if the browser is closed.
func (s Store) ReconcileLXCDeletions(ctx context.Context) error {
	rows, err := s.DB.QueryContext(ctx, "SELECT p.name,d.node,d.upid FROM lxc_deletions d JOIN proxmox_hosts p ON p.id=d.pve_host_id WHERE d.upid!=''")
	if err != nil {
		return err
	}
	var pending []LXCDeletion
	for rows.Next() {
		var d LXCDeletion
		if err = rows.Scan(&d.Name, &d.Node, &d.UPID); err != nil {
			rows.Close()
			return err
		}
		pending = append(pending, d)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, d := range pending {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		c, err := s.PVEClient(ctx, d.Name)
		if err != nil {
			continue
		}
		status, err := c.Task(ctx, d.Node, d.UPID)
		if err == nil {
			if err = s.FinishLXCDeletion(ctx, d.Name, d.Node, d.UPID, status); err != nil {
				return err
			}
		}
	}
	return nil
}
