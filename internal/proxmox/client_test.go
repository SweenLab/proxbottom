package proxmox

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestPinnedClient(t *testing.T) {
	var requests int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "PVEAPIToken=test@pve!preview=fixture-secret" {
			t.Error("incorrect authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api2/json/nodes":
			fmt.Fprint(w, `{"data":[{"node":"fixture","status":"online"}]}`)
		case "GET /api2/json/nodes/fixture/lxc":
			fmt.Fprint(w, `{"data":[{"vmid":100,"name":"demo","status":"running"}]}`)
		case "POST /api2/json/nodes/fixture/lxc/100/status/reboot":
			fmt.Fprint(w, `{"data":"UPID:fixture:test:"}`)
		case "GET /api2/json/nodes/fixture/tasks/UPID:fixture:test:/status":
			fmt.Fprint(w, `{"data":{"status":"stopped","exitstatus":"OK"}}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	addr, p, _ := net.SplitHostPort(u.Host)
	port, _ := strconv.Atoi(p)
	h := Host{Name: "test", Address: addr, Port: port, TokenID: "test@pve!preview", Fingerprint: fingerprint(server.Certificate().Raw)}
	observed, err := Observe(context.Background(), addr, port)
	if err != nil || observed != h.Fingerprint {
		t.Fatalf("observe %v", err)
	}
	c, err := New(h, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	n, err := c.Inventory(context.Background())
	if err != nil || len(n) != 1 || len(n[0].LXCs) != 1 {
		t.Fatalf("inventory: %+v %v", n, err)
	}
	upid, err := c.Action(context.Background(), "fixture", 100, "reboot")
	if err != nil {
		t.Fatal(err)
	}
	task, err := c.Task(context.Background(), "fixture", upid)
	if err != nil || task.ExitStatus != "OK" {
		t.Fatalf("task %+v %v", task, err)
	}
	if _, err = c.Action(context.Background(), "fixture", 100, "stop"); err == nil {
		t.Fatal("force stop allowed")
	}
	if requests != 4 {
		t.Fatal("unexpected requests")
	}
	h.Fingerprint = strings.Repeat("0", 64)
	c, err = New(h, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Inventory(context.Background()); err == nil || requests != 4 {
		t.Fatal("incorrect pin reached authenticated API")
	}
}
