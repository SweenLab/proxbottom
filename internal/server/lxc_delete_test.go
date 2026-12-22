package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/proxmox"
)

func TestDeleteLXC(t *testing.T) {
	var deletes atomic.Int32
	var state, taskState atomic.Value
	state.Store("stopped")
	taskState.Store("running")
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api2/json") {
		case "GET /nodes":
			fmt.Fprint(w, `{"data":[{"node":"pve","status":"online"}]}`)
		case "GET /nodes/pve/lxc":
			fmt.Fprintf(w, `{"data":[{"vmid":123,"name":"demo","status":%q},{"vmid":124,"name":"other","status":"stopped"}]}`, state.Load())
		case "POST /access/ticket":
			r.ParseForm()
			if r.Form.Get("username") != "root@pam" || r.Form.Get("password") != "fixture-password" {
				t.Error("unexpected temporary login")
			}
			fmt.Fprint(w, `{"data":{"ticket":"PVE:fixture","CSRFPreventionToken":"fixture-csrf"}}`)
		case "DELETE /nodes/pve/lxc/123":
			deletes.Add(1)
			// No force, purge, disk or lock overrides, even with temporary admin.
			if r.URL.RawQuery != "" || r.ContentLength != 0 {
				t.Error("unexpected destroy parameters")
			}
			if r.Header.Get("Authorization") == "PVEAPIToken=fixture@pve!test=fixture-secret" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			cookie, err := r.Cookie("PVEAuthCookie")
			if err != nil || cookie.Value != "PVE:fixture" || r.Header.Get("CSRFPreventionToken") != "fixture-csrf" {
				t.Error("missing temporary ticket or CSRF")
			}
			fmt.Fprintf(w, `{"data":"UPID:pve:fixture:%d:"}`, deletes.Load())
		case "GET /nodes/pve/tasks/UPID:pve:fixture:2:/status", "GET /nodes/pve/tasks/UPID:pve:fixture:3:/status":
			status := taskState.Load().(string)
			if status == "running" {
				fmt.Fprint(w, `{"data":{"status":"running"}}`)
			} else {
				fmt.Fprintf(w, `{"data":{"status":"stopped","exitstatus":%q}}`, status)
			}
		default:
			t.Errorf("unexpected Proxmox request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer pve.Close()
	u, _ := url.Parse(pve.URL)
	address, rawPort, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(rawPort)
	sum := sha256.Sum256(pve.Certificate().Raw)

	dir := t.TempDir()
	db, err := database.Open(t.Context(), filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := hosts.Store{DB: db, DataDir: dir}
	if err := s.AddPVE(t.Context(), proxmox.Host{Name: "fixture", Address: address, Port: port, TokenID: "fixture@pve!test", Fingerprint: hex.EncodeToString(sum[:])}, "fixture-secret"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerPVE(func(pattern string, handler http.HandlerFunc) { mux.HandleFunc(pattern, handler) }, s)
	target := "/api/proxmox/fixture/nodes/pve/lxc/123/delete"
	request := func(body string, status int, contains string, wantDeletes int32) {
		t.Helper()
		r := httptest.NewRequest("POST", target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), contains) || deletes.Load() != wantDeletes {
			t.Fatalf("got %d %q (delete count %d), want %d %q (delete count %d)", w.Code, w.Body.String(), deletes.Load(), status, contains, wantDeletes)
		}
	}
	request(`{"hostname":"demo","confirm_vmid":"124"}`, 400, "exact LXC ID", 0)
	request(`{"hostname":"other","confirm_vmid":"123"}`, 400, "hostname changed", 0)
	state.Store("running")
	request(`{"hostname":"demo","confirm_vmid":"123"}`, 400, "shut down", 0)
	state.Store("stopped")

	const hostID = "0123456789abcdef0123456789abcdef"
	const otherID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	for _, query := range []string{
		"INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES('" + hostID + "','demo','192.0.2.10',22,'root','fixture','password')",
		"INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES('" + otherID + "','other','192.0.2.11',22,'root','fixture','password')",
		"INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) SELECT id,'pve',123,'" + hostID + "' FROM proxmox_hosts WHERE name='fixture'",
		"INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) SELECT id,'pve',124,'" + otherID + "' FROM proxmox_hosts WHERE name='fixture'",
		"INSERT INTO schedules(host_id,project,interval_hours,next_at) VALUES('" + hostID + "','demo',24,1),('" + otherID + "','other',24,1)",
		"INSERT INTO compose_overrides(host_id,project,config) VALUES('" + hostID + "','demo','{}'),('" + otherID + "','other','{}')",
		"INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) VALUES('" + hostID + "','demo','{}','manual','queued',1),('" + otherID + "','other','{}','manual','success',1)",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	secretPath := filepath.Join(dir, "ssh", hostID+".enc")
	if err := os.WriteFile(secretPath, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	count := func(table, field, id string, want int) {
		t.Helper()
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE "+field+"=?", id).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: %d want %d (%v)", table, n, want, err)
		}
	}
	admin := `{"hostname":"demo","confirm_vmid":"123","username":"root@pam","password":"fixture-password"}`
	request(admin, 409, "queued or running", 0)
	if _, err := db.Exec("UPDATE update_jobs SET status='success' WHERE host_id=?", hostID); err != nil {
		t.Fatal(err)
	}
	request(`{"hostname":"demo","confirm_vmid":"123"}`, 400, "HTTP 403", 1)
	count("hosts", "id", hostID, 1)
	count("lxc_deletions", "ssh_host_id", hostID, 0)
	request(admin, 202, "UPID:pve:fixture:2:", 2)
	count("hosts", "id", hostID, 1)
	count("lxc_deletions", "ssh_host_id", hostID, 1)
	if _, err := db.Exec("INSERT INTO update_jobs(host_id,project,config,trigger,status,created_at) VALUES(?,'demo','{}','manual','queued',2)", hostID); err == nil {
		t.Fatal("queued update during deletion")
	}
	if err := s.SetPVELink(t.Context(), "fixture", "pve", 123, ""); err == nil {
		t.Fatal("unlinked while deleting")
	}
	poll := func(upid, want string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/proxmox/fixture/nodes/pve/task?upid="+upid, nil))
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("task: %d %s", w.Code, w.Body.String())
		}
	}
	poll("UPID:pve:fixture:2:", `"status":"running"`)
	taskState.Store("fixture failure")
	poll("UPID:pve:fixture:2:", `"exitstatus":"fixture failure"`)
	count("lxc_deletions", "ssh_host_id", hostID, 0)
	count("hosts", "id", hostID, 1)
	count("schedules", "host_id", hostID, 1)
	if _, err := os.Stat(secretPath); err != nil {
		t.Fatal("removed secret after failed deletion")
	}
	taskState.Store("running")
	request(admin, 202, "UPID:pve:fixture:3:", 3)
	taskState.Store("OK")
	// Recovery uses the persisted task independently of the browser.
	if err := s.ReconcileLXCDeletions(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"hosts", "id"}, {"schedules", "host_id"}, {"compose_overrides", "host_id"}, {"update_jobs", "host_id"}, {"proxmox_lxc_links", "ssh_host_id"}} {
		count(pair[0], pair[1], hostID, 0)
		count(pair[0], pair[1], otherID, 1)
	}
	count("lxc_deletions", "ssh_host_id", hostID, 0)
	if _, err := os.Stat(secretPath); !os.IsNotExist(err) {
		t.Fatal("credential not removed")
	}
	// Reconciliation is idempotent.
	poll("UPID:pve:fixture:3:", `"exitstatus":"OK"`)
}
