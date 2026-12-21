package hosts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"os"
	"time"

	"golang.org/x/crypto/ssh"
)

// EnrollDiscoveredLXC verifies the selected live guest and SSH identity before
// storing any credential. Host and link are committed together; existing
// enrollments are never overwritten. The only remote Docker actions are reads.
func (s Store) EnrollDiscoveredLXC(ctx context.Context, server, node string, vmid int, h Host, password []byte) (Inventory, error) {
	return s.enrollDiscoveredLXC(ctx, server, node, vmid, h, password, Discover)
}

func (s Store) enrollDiscoveredLXC(ctx context.Context, server, node string, vmid int, h Host, password []byte, discover func(context.Context, Host, ssh.AuthMethod, map[string]ComposeContext) (Inventory, error)) (Inventory, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := h.Validate(); err != nil {
		return Inventory{}, err
	}
	if h.Auth != "password" || len(password) == 0 || len(password) > 4096 {
		return Inventory{}, errors.New("provide a non-empty SSH password (maximum 4096 bytes)")
	}
	ip := net.ParseIP(h.Address)
	if ip == nil || !ip.IsGlobalUnicast() {
		return Inventory{}, errors.New("choose a live IP reported by the LXC")
	}
	pveID, _, err := s.pveByName(ctx, server)
	if err != nil {
		return Inventory{}, errors.New("Proxmox host not found")
	}
	var exists int
	if err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM proxmox_lxc_links WHERE pve_host_id=? AND node=? AND vmid=?) OR EXISTS(SELECT 1 FROM hosts WHERE name=? OR (address=? AND port=?))", pveID, node, vmid, h.Name, h.Address, h.Port).Scan(&exists); err != nil {
		return Inventory{}, errors.New("could not check existing connections")
	}
	if exists != 0 {
		return Inventory{}, errors.New("already connected or host name/address in use; link the existing connection or configure individually")
	}
	client, err := s.PVEClient(ctx, server)
	if err != nil {
		return Inventory{}, err
	}
	inventory, err := client.Inventory(ctx)
	if err != nil {
		return Inventory{}, err
	}
	running := false
	for _, n := range inventory {
		if n.Name == node {
			for _, l := range n.LXCs {
				if l.VMID == vmid && l.Status == "running" {
					running = true
				}
			}
		}
	}
	if !running {
		return Inventory{}, errors.New("LXC is not visible and running; refresh discovery")
	}
	addresses, err := client.Addresses(ctx, node, vmid)
	if err != nil {
		return Inventory{}, errors.New("could not verify the current LXC addresses; refresh discovery")
	}
	found := false
	for _, a := range addresses {
		if parsed := net.ParseIP(a.Address); parsed != nil && parsed.Equal(ip) {
			found = true
			break
		}
	}
	if !found {
		return Inventory{}, errors.New("LXC IP changed or is no longer reported; refresh discovery")
	}
	inv, err := discover(ctx, h, ssh.Password(string(password)), nil)
	if err != nil {
		return Inventory{}, err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return Inventory{}, err
	}
	h.ID = hex.EncodeToString(id[:])
	filename, err := s.writeSecret(h, password)
	if err != nil {
		return Inventory{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(filename)
		}
	}()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Inventory{}, err
	}
	defer tx.Rollback()
	// Check again within the transaction; another session may have enrolled while
	// discovery was running. Do not replace a previously configured host or link.
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM hosts WHERE address=? AND port=?)", h.Address, h.Port).Scan(&exists); err != nil {
		return Inventory{}, err
	}
	if exists != 0 {
		return Inventory{}, errors.New("SSH address already enrolled; link existing host instead")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES (?,?,?,?,?,?,?)", h.ID, h.Name, h.Address, h.Port, h.Username, h.Fingerprint, h.Auth); err != nil {
		return Inventory{}, errors.New("host name or connection already exists")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) VALUES(?,?,?,?)", pveID, node, vmid, h.ID); err != nil {
		return Inventory{}, errors.New("LXC already linked or Proxmox connection removed")
	}
	if err = tx.Commit(); err != nil {
		return Inventory{}, errors.New("could not save host and link")
	}
	committed = true
	return inv, nil
}
