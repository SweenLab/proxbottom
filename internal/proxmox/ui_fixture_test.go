package proxmox

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

// Browser-only simulation. Never connects to real Proxmox hosts.
func TestBrowserPVEFixture(t *testing.T) {
	if os.Getenv("PROXBOTTOM_PVE_UI_FIXTURE") != "1" {
		t.Skip("isolated browser preview only")
	}
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "PVEAPIToken=test@pve!preview=fixture-secret" {
			w.WriteHeader(401)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api2/json/nodes":
			fmt.Fprint(w, `{"data":[{"node":"fixture","status":"online"}]}`)
		case "GET /api2/json/nodes/fixture/lxc":
			fmt.Fprint(w, `{"data":[{"vmid":100,"name":"test-lxc","status":"running","cpus":2,"mem":134217728,"maxmem":2147483648}]}`)
		case "POST /api2/json/nodes/fixture/lxc/100/status/reboot":
			fmt.Fprint(w, `{"data":"UPID:fixture:test:"}`)
		case "GET /api2/json/nodes/fixture/tasks/UPID:fixture:test:/status":
			fmt.Fprint(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	fmt.Printf("PVE fixture %s fingerprint=%s\n", s.URL, fingerprint(s.Certificate().Raw))
	time.Sleep(8 * time.Minute)
}
