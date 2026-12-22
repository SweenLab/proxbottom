package proxmox

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestLifecycleAPI(t *testing.T) {
	var newID string
	const node = "pve"
	const oldID = "proxbottom-0123456789abcdef"
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		out := "null"
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api2/json") {
		case "GET /nodes/pve/storage":
			if r.URL.Query().Get("enabled") != "1" {
				t.Error("missing storage query")
			}
			out = `[{"storage":"local","content":"vztmpl,backup","active":1,"enabled":1},{"storage":"local-lvm","content":"rootdir","active":1,"enabled":1}]`
		case "GET /nodes/pve/storage/local/content":
			if r.URL.Query().Get("content") != "vztmpl" {
				t.Error("missing template filter")
			}
			out = `[{"volid":"local:vztmpl/debian.tar.zst"}]`
		case "GET /cluster/nextid":
			out = `"111"`
		case "GET /nodes/pve/network":
			out = `[{"iface":"vmbr0","type":"bridge"},{"iface":"eth0","type":"eth"}]`
		case "POST /nodes/pve/lxc":
			for k, v := range map[string]string{"vmid": "111", "rootfs": "local-lvm:8", "net0": "name=eth0,bridge=vmbr0,ip=10.0.0.111/24,gw=10.0.0.1,mtu=1450", "features": "nesting=1,keyctl=1", "start": "1", "tags": "docker;homelab"} {
				if r.Form.Get(k) != v {
					t.Errorf("%s: %s", k, r.Form.Get(k))
				}
			}
			if r.Form.Has("force") {
				t.Error("force create")
			}
			out = `"UPID:pve:create:"`
		case "GET /nodes/pve/lxc/111/config":
			out = `{"hostname":"demo"}`
		case "GET /cluster/backup":
			out = `[{"id":"` + oldID + `","node":"pve","vmid":"111","storage":"local","schedule":"02:00","mode":"snapshot","comment":"ProxBottom managed LXC backup","enabled":1},{"id":"foreign","node":"pve","vmid":"111","comment":"manual"}]`
		case "POST /nodes/pve/vzdump":
			if r.Form.Get("vmid") != "111" || r.Form.Get("storage") != "local" {
				t.Error("wrong backup target")
			}
			out = `"UPID:pve:backup:"`
		case "POST /cluster/backup":
			newID = r.Form.Get("id")
			if !backupID.MatchString(newID) || r.Form.Get("schedule") != "mon,fri 02:15" || r.Form.Get("vmid") != "111" {
				t.Error("wrong backup schedule")
			}
		case "GET /cluster/backup/" + oldID:
			out = `{"node":"pve","vmid":"111","comment":"ProxBottom managed LXC backup"}`
		case "DELETE /cluster/backup/" + oldID:
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
			return
		}
		fmt.Fprintf(w, `{"data":%s}`, out)
	}))
	defer s.Close()
	u, _ := url.Parse(s.URL)
	a, p, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(p)
	c, e := New(Host{Name: "test", Address: a, Port: port, TokenID: "test@pve!test", Fingerprint: fingerprint(s.Certificate().Raw)}, "fixture-secret")
	if e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	opt, e := c.CreateOptions(ctx, node)
	if e != nil || opt.VMID != 111 || len(opt.RootStorage) != 1 || len(opt.Templates) != 1 || len(opt.Bridges) != 1 {
		t.Fatalf("options %+v %v", opt, e)
	}
	in := CreateLXC{VMID: 111, Hostname: "demo", Tags: "docker, homelab;docker", Template: "local:vztmpl/debian.tar.zst", Storage: "local-lvm", Disk: 8, Cores: 2, Memory: 512, Bridge: "vmbr0", IP: "10.0.0.111/24", Gateway: "10.0.0.1", MTU: 1450, RootPassword: "fixture-password", Unprivileged: true, Nesting: true, Start: true}
	if r, e := c.CreateGuest(ctx, node, in); e != nil || r.UPID == "" {
		t.Fatalf("create %+v %v", r, e)
	}
	in.Bridge = "vmbr0,ip=dhcp"
	if _, e := in.params(); e == nil {
		t.Fatal("invalid bridge accepted")
	}
	b, e := c.BackupOptions(ctx, node, 111)
	if e != nil || len(b.Storage) != 1 || len(b.Jobs) != 1 {
		t.Fatalf("backup options %+v %v", b, e)
	}
	if _, e = c.Backup(ctx, node, 111, BackupRequest{Action: "run", Storage: "local", Mode: "snapshot"}); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Backup(ctx, node, 111, BackupRequest{Action: "schedule", Storage: "local", Mode: "snapshot", Days: []int{1, 5}, Time: "02:15"}); e != nil || newID == "" {
		t.Fatalf("schedule %v", e)
	}
	if _, e = c.Backup(ctx, node, 111, BackupRequest{Action: "delete", JobID: oldID}); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Backup(ctx, node, 111, BackupRequest{Action: "delete", JobID: "foreign"}); e == nil {
		t.Fatal("foreign job allowed")
	}
	if (BackupJob{ID: oldID, Node: node, VMID: json.RawMessage(`"111,112"`), Comment: "ProxBottom managed LXC backup"}).owned(node, 111) {
		t.Fatal("multi-LXC job accepted")
	}
}

func TestTUNPassthroughAtCreation(t *testing.T) {
	in := CreateLXC{VMID: 123, Hostname: "demo", Template: "local:vztmpl/debian.tar.zst", Storage: "local-lvm", Disk: 8, Cores: 2, Memory: 512, Bridge: "vmbr0", IP: "dhcp", RootPassword: "fixture", Unprivileged: true, Start: true}
	p, e := in.params()
	if e != nil || p.Has("dev0") {
		t.Fatalf("unexpected device without Tailscale: %v %v", p, e)
	}
	in.TUN = true
	p, e = in.params()
	if e != nil || p.Get("dev0") != "/dev/net/tun" || p.Get("features") != "nesting=1,keyctl=1" {
		t.Fatalf("TUN: %v %v", p, e)
	}
	if p.Has("force") {
		t.Fatal("force used")
	}
}

func TestLXCMinimumDiskAndTags(t *testing.T) {
	in := CreateLXC{VMID: 123, Hostname: "demo", Template: "local:vztmpl/debian.tar.zst", Storage: "local-lvm", Disk: 5, Cores: 2, Memory: 512, Bridge: "vmbr0", IP: "dhcp", RootPassword: "fixture"}
	p, err := in.params()
	if err != nil || p.Get("rootfs") != "local-lvm:5" || p.Has("tags") {
		t.Fatalf("minimum disk or empty tags: %v %v", p, err)
	}
	in.Disk = 4
	if _, err = in.params(); err == nil {
		t.Fatal("disk below minimum accepted")
	}
	in.Disk = 5
	in.Tags = "docker, homelab; docker; +admin-tag"
	p, err = in.params()
	if err != nil || p.Get("tags") != "docker;homelab;+admin-tag" {
		t.Fatalf("tag normalization: %v %v", p, err)
	}
	in.Tags = "invalid tag"
	if _, err = in.params(); err == nil {
		t.Fatal("invalid tag accepted")
	}
}
