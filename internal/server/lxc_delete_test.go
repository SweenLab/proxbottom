package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	var state atomic.Value
	state.Store("stopped")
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
			fmt.Fprint(w, `{"data":"UPID:pve:fixture:"}`)
		case "GET /nodes/pve/tasks/UPID:pve:fixture:/status":
			fmt.Fprint(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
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

	for _, query := range []string{
		"INSERT INTO hosts(id,name,address,port,username,fingerprint,auth) VALUES('docker','demo','192.0.2.10',22,'root','fixture','password')",
		"INSERT INTO proxmox_lxc_links(pve_host_id,node,vmid,ssh_host_id) SELECT id,'pve',123,'docker' FROM proxmox_hosts WHERE name='fixture'",
	} {
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	request(`{"hostname":"demo","confirm_vmid":"123"}`, 409, "saved Docker host", 0)
	if _, err := db.Exec("DELETE FROM hosts WHERE id='docker'"); err != nil {
		t.Fatal(err)
	}
	request(`{"hostname":"demo","confirm_vmid":"123"}`, 400, "HTTP 403", 1)
	request(`{"hostname":"demo","confirm_vmid":"123","username":"root@pam","password":"fixture-password"}`, 202, "UPID:pve:fixture:", 2)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/proxmox/fixture/nodes/pve/task?upid=UPID:pve:fixture:", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"exitstatus":"OK"`) {
		t.Fatalf("task: %d %s", w.Code, w.Body.String())
	}
}
