package proxmox

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"testing"
)

func TestLXCAddresses(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api2/json/nodes/node/lxc/100/interfaces" || r.Method != "GET" || r.Header.Get("Authorization") != "PVEAPIToken=test@pve!preview=fixture-secret" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `{"data":[{"name":"lo","inet":"127.0.0.1/8"},{"name":"eth0","inet":"10.10.10.100/24","ip-addresses":[{"ip-address":"10.10.10.100"},{"ip-address":"fe80::1"},{"ip-address":"fd00::100"}]},{"name":"tailscale0","inet":"100.106.25.100/32"},{"name":"docker0","inet":"172.17.0.1/16"},{"name":"br-deadbeef","inet":"172.18.0.1/16"},{"name":"eth1","inet":"invalid"}]}`)
	}))
	defer s.Close()
	address, portString, _ := net.SplitHostPort(s.Listener.Addr().String())
	port, _ := strconv.Atoi(portString)
	c, err := New(Host{Name: "fixture", Address: address, Port: port, TokenID: "test@pve!preview", Fingerprint: fingerprint(s.Certificate().Raw)}, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Addresses(context.Background(), "node", 100)
	want := []Address{{"eth0", "10.10.10.100"}, {"eth0", "fd00::100"}, {"tailscale0", "100.106.25.100"}}
	if err != nil || !reflect.DeepEqual(rows, want) {
		t.Fatalf("addresses %v err %v; want %v", rows, err, want)
	}
	if _, err = c.Addresses(context.Background(), "node/other", 100); err == nil {
		t.Fatal("invalid node permitted")
	}
}
