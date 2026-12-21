package hosts

import (
	"context"
	"github.com/SweenLab/proxbottom/internal/database"
	"golang.org/x/crypto/ssh"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveConnection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Store{DB: db, DataDir: dir}
	add := func(name, address string) Host {
		t.Helper()
		h := Host{Name: name, Address: address, Port: 22, Username: "tester", Auth: "password", Fingerprint: ssh.FingerprintSHA256(randomSigner(t).PublicKey())}
		if _, err := s.Add(ctx, h, []byte("fixture-only-password")); err != nil {
			t.Fatal(err)
		}
		h, err := s.Get(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	h := add("first", "192.0.2.100")
	other := add("other", "192.0.2.101")
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	for _, host := range []Host{h, other} {
		exec("INSERT INTO compose_overrides(host_id,project,config) VALUES(?, 'demo','{}')", host.ID)
		exec("INSERT INTO schedules(host_id,project,interval_hours,next_at) VALUES(?, 'demo',24,1)", host.ID)
		exec("INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) VALUES(?, 'demo','{}','manual','success',1)", host.ID)
	}
	exec("INSERT INTO proxmox_hosts(id,name,address,port,token_id,fingerprint) VALUES('pve','pve','192.0.2.1',8006,'test@pve!token','fixture')")
	exec("INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) VALUES('pve','node',100,?)", h.ID)
	exec("INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) VALUES('pve','node',101,?)", other.ID)
	exec("INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) VALUES(?, 'demo','{}','manual','queued',2)", h.ID)
	for _, state := range []string{"queued", "running"} {
		exec("UPDATE update_jobs SET status=? WHERE host_id=? AND created_at=2", state, h.ID)
		if err := s.Remove(ctx, h); err == nil || !strings.Contains(err.Error(), "queued or running") {
			t.Fatalf("active removal: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ssh", h.ID+".enc")); err != nil {
			t.Fatal(err)
		}
	}
	exec("UPDATE update_jobs SET status='success' WHERE host_id=?", h.ID)
	if err := s.Remove(ctx, h); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"hosts", "id"}, {"update_jobs", "host_id"}, {"schedules", "host_id"}, {"compose_overrides", "host_id"}, {"proxmox_lxc_links", "ssh_host_id"}} {
		for _, test := range []struct {
			id   string
			want int
		}{{h.ID, 0}, {other.ID, 1}} {
			var n int
			if err := db.QueryRow("SELECT COUNT(*) FROM "+pair[0]+" WHERE "+pair[1]+"=?", test.id).Scan(&n); err != nil || n != test.want {
				t.Fatalf("%s: count %d want %d err %v", pair[0], n, test.want, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "ssh", h.ID+".enc")); !os.IsNotExist(err) {
		t.Fatal("credential not removed")
	}
	if _, err := os.Stat(filepath.Join(dir, "ssh", other.ID+".enc")); err != nil {
		t.Fatal(err)
	}
	replacement := add(h.Name, h.Address)
	if replacement.ID == h.ID {
		t.Fatal("old identity reused")
	}
	if err := s.Remove(ctx, h); err == nil {
		t.Fatal("stale deletion accepted")
	}
	if _, err := s.Get(ctx, replacement.Name); err != nil {
		t.Fatal(err)
	}
	if err := s.RemovePVE(ctx, "pve"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, other.Name); err != nil {
		t.Fatal("removing Proxmox deleted Docker connection")
	}
}
