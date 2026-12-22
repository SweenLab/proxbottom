package hosts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"github.com/SweenLab/proxbottom/internal/proxmox"
	"os"
	"path/filepath"
)

// Token credentials share the existing encrypted credential store, but have a
// distinct authenticated domain and are never represented as SSH enrollments.
func pveCredential(id string, h proxmox.Host) Host {
	return Host{ID: id, Name: h.Name, Address: h.Address, Port: h.Port, Username: h.TokenID, Fingerprint: h.Fingerprint, Auth: "pve-token"}
}
func (s Store) AddPVE(ctx context.Context, h proxmox.Host, secret string) error {
	c, err := proxmox.New(h, secret)
	if err != nil {
		return err
	}
	if _, err = c.Inventory(ctx); err != nil {
		return err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	key := hex.EncodeToString(id[:])
	raw := []byte(secret)
	defer clear(raw)
	filename, err := s.writeSecret(pveCredential(key, h), raw)
	if err != nil {
		return err
	}
	if _, err = s.DB.ExecContext(ctx, "INSERT INTO proxmox_hosts(id,name,address,port,token_id,fingerprint) VALUES(?,?,?,?,?,?)", key, h.Name, h.Address, h.Port, h.TokenID, h.Fingerprint); err != nil {
		_ = os.Remove(filename)
		return errors.New("Proxmox connection already exists or could not be saved")
	}
	return nil
}
func (s Store) ListPVE(ctx context.Context) ([]proxmox.Host, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT name,address,port,token_id,fingerprint FROM proxmox_hosts ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []proxmox.Host{}
	for rows.Next() {
		var h proxmox.Host
		if err = rows.Scan(&h.Name, &h.Address, &h.Port, &h.TokenID, &h.Fingerprint); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
func (s Store) pveByName(ctx context.Context, name string) (string, proxmox.Host, error) {
	var h proxmox.Host
	var id string
	err := s.DB.QueryRowContext(ctx, "SELECT id,name,address,port,token_id,fingerprint FROM proxmox_hosts WHERE name=?", name).Scan(&id, &h.Name, &h.Address, &h.Port, &h.TokenID, &h.Fingerprint)
	return id, h, err
}
func (s Store) PVEClient(ctx context.Context, name string) (*proxmox.Client, error) {
	id, h, err := s.pveByName(ctx, name)
	if err != nil {
		return nil, errors.New("Proxmox host not found")
	}
	raw, err := s.readSecret(pveCredential(id, h))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return proxmox.New(h, string(raw))
}
func (s Store) RemovePVE(ctx context.Context, name string) error {
	id, _, err := s.pveByName(ctx, name)
	if err != nil {
		return errors.New("Proxmox host not found")
	}
	if _, err = s.DB.ExecContext(ctx, "DELETE FROM proxmox_hosts WHERE id=?", id); err != nil {
		return err
	}
	if keyIDPattern.MatchString(id) {
		_ = os.Remove(filepath.Join(s.DataDir, "ssh", id+".enc"))
	}
	return nil
}

type PVELink struct {
	Node    string `json:"node"`
	VMID    int    `json:"vmid"`
	SSHHost string `json:"ssh_host"`
}

func (s Store) PVELinks(ctx context.Context, name string) ([]PVELink, error) {
	id, _, err := s.pveByName(ctx, name)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT l.node,l.vmid,h.name FROM proxmox_lxc_links l JOIN hosts h ON h.id=l.ssh_host_id WHERE l.pve_host_id=?", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []PVELink{}
	for rows.Next() {
		var l PVELink
		if err = rows.Scan(&l.Node, &l.VMID, &l.SSHHost); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
func (s Store) SetPVELink(ctx context.Context, name, node string, vmid int, sshHost string) error {
	id, _, err := s.pveByName(ctx, name)
	if err != nil {
		return errors.New("Proxmox host not found")
	}
	if sshHost == "" {
		result, err := s.DB.ExecContext(ctx, "DELETE FROM proxmox_lxc_links WHERE pve_host_id=? AND node=? AND vmid=? AND NOT EXISTS(SELECT 1 FROM lxc_deletions WHERE pve_host_id=? AND node=? AND vmid=?)", id, node, vmid, id, node, vmid)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n == 0 {
			var pending int
			if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM lxc_deletions WHERE pve_host_id=? AND node=? AND vmid=?)", id, node, vmid).Scan(&pending); err != nil || pending != 0 {
				return errors.New("LXC deletion pending")
			}
		}
		return nil
	}
	c, err := s.PVEClient(ctx, name)
	if err != nil {
		return err
	}
	inv, err := c.Inventory(ctx)
	if err != nil {
		return err
	}
	found := false
	for _, n := range inv {
		if n.Name == node {
			for _, l := range n.LXCs {
				if l.VMID == vmid {
					found = true
				}
			}
		}
	}
	if !found {
		return errors.New("LXC not found in Proxmox inventory")
	}
	h, err := s.Get(ctx, sshHost)
	if err != nil {
		return errors.New("SSH host not found")
	}
	_, err = s.DB.ExecContext(ctx, "INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) VALUES(?,?,?,?) ON CONFLICT(pve_host_id,node,vmid) DO UPDATE SET ssh_host_id=excluded.ssh_host_id", id, node, vmid, h.ID)
	if err != nil {
		return errors.New("SSH host may already be linked to another LXC")
	}
	return nil
}
