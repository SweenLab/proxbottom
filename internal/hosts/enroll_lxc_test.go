package hosts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/SweenLab/proxbottom/internal/database"
	"github.com/SweenLab/proxbottom/internal/proxmox"
	"golang.org/x/crypto/ssh"
)

func TestEnrollDiscoveredLXC(t *testing.T) {
	ctx := context.Background()
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "PVEAPIToken=test@pve!preview=fixture-secret" {
			t.Errorf("unexpected Proxmox request")
			w.WriteHeader(400)
			return
		}
		switch r.URL.Path {
		case "/api2/json/nodes":
			fmt.Fprint(w, `{"data":[{"node":"node","status":"online"}]}`)
		case "/api2/json/nodes/node/lxc":
			fmt.Fprint(w, `{"data":[{"vmid":100,"name":"first","status":"running"},{"vmid":101,"name":"second","status":"running"},{"vmid":102,"name":"stopped","status":"stopped"}]}`)
		case "/api2/json/nodes/node/lxc/100/interfaces":
			fmt.Fprint(w, `{"data":[{"name":"eth0","inet":"192.0.2.10/24"}]}`)
		case "/api2/json/nodes/node/lxc/101/interfaces":
			fmt.Fprint(w, `{"data":[{"name":"eth0","inet":"192.0.2.11/24"}]}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer fixture.Close()
	dir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := Store{DB: db, DataDir: dir}
	address, portString, _ := net.SplitHostPort(fixture.Listener.Addr().String())
	port, _ := strconv.Atoi(portString)
	pin, err := proxmox.Observe(ctx, address, port)
	if err != nil {
		t.Fatal(err)
	}
	err = s.AddPVE(ctx, proxmox.Host{Name: "pve", Address: address, Port: port, TokenID: "test@pve!preview", Fingerprint: pin}, "fixture-secret")
	if err != nil {
		t.Fatal(err)
	}
	password := []byte("fixture-only-password")
	var failDocker atomic.Bool
	h, auths, commands := sshFixture(t, randomSigner(t), nil, password, func(command string) ([]byte, error) {
		if command != listCommand {
			t.Errorf("unexpected command %s", command)
			return nil, errors.New("not allowed")
		}
		if failDocker.Load() {
			return nil, errors.New("Docker unavailable")
		}
		return nil, nil
	})
	// Route TEST-NET addresses only to the isolated loopback SSH fixture.
	// Production uses the address as validated against live PVE inventory.
	discover := func(ctx context.Context, h Host, auth ssh.AuthMethod, overrides map[string]ComposeContext) (Inventory, error) {
		if h.Address != "192.0.2.10" && h.Address != "192.0.2.11" {
			t.Fatalf("unverified address reached discovery: %s", h.Address)
		}
		h.Address = "127.0.0.1"
		return Discover(ctx, h, auth, overrides)
	}
	h.Name = "first"
	h.Address = "192.0.2.10"
	h.Auth = "password"
	check := func(want int) {
		t.Helper()
		rows, err := s.List(ctx)
		if err != nil || len(rows) != want {
			t.Fatalf("hosts: %v, %v; want %d", rows, err, want)
		}
		links, err := s.PVELinks(ctx, "pve")
		if err != nil || len(links) != want {
			t.Fatalf("links: %v, %v; want %d", links, err, want)
		}
		files, err := filepath.Glob(filepath.Join(dir, "ssh", "*.enc"))
		if err != nil || len(files) != want+1 {
			t.Fatalf("encrypted credentials: %v, %v; want %d", files, err, want+1)
		}
	}
	invalid := h
	invalid.Address = "192.0.2.99"
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, invalid, password, discover); err == nil || !strings.Contains(err.Error(), "IP changed") {
		t.Fatalf("changed IP: %v", err)
	}
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 102, h, password, discover); err == nil || !strings.Contains(err.Error(), "not visible and running") {
		t.Fatalf("stopped: %v", err)
	}
	if auths.Load() != 0 {
		t.Fatal("invalid targets reached SSH")
	}
	wrongPin := h
	wrongPin.Fingerprint = ssh.FingerprintSHA256(randomSigner(t).PublicKey())
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, wrongPin, password, discover); err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("pin: %v", err)
	}
	if auths.Load() != 0 {
		t.Fatal("incorrect fingerprint reached authentication")
	}
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, h, []byte("wrong"), discover); err == nil {
		t.Fatal("wrong password accepted")
	}
	check(0)
	failDocker.Store(true)
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, h, password, discover); err == nil || !strings.Contains(err.Error(), "Docker inspection failed") {
		t.Fatalf("Docker failure: %v", err)
	}
	check(0)
	failDocker.Store(false)
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, h, password, discover); err != nil {
		t.Fatal(err)
	}
	check(1)
	stored, err := s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	decrypted, err := s.readSecret(stored[0])
	if err != nil || !bytes.Equal(decrypted, password) {
		t.Fatal("wrong stored credential")
	}
	clear(decrypted)
	raw, err := os.ReadFile(filepath.Join(dir, "ssh", stored[0].ID+".enc"))
	if err != nil || bytes.Contains(raw, password) {
		t.Fatal("credential not encrypted")
	}
	before := auths.Load()
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 100, h, password, discover); err == nil {
		t.Fatal("duplicate accepted")
	}
	if auths.Load() != before {
		t.Fatal("duplicate attempted authentication")
	}
	second := h
	second.Name = "second"
	second.Address = "192.0.2.11"
	failDocker.Store(true)
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 101, second, password, discover); err == nil {
		t.Fatal("failed second guest accepted")
	}
	check(1)
	if commands.Load() != 3 {
		t.Fatalf("unexpected number of Docker reads: %d", commands.Load())
	}
	// A completely different SSH endpoint and password must enroll without
	// changing the first guest's saved credentials.
	secondPassword := []byte("different-fixture-password")
	secondSSH, _, secondCommands := sshFixture(t, randomSigner(t), nil, secondPassword, func(command string) ([]byte, error) {
		if command != listCommand {
			return nil, errors.New("unexpected command")
		}
		return nil, nil
	})
	second.Port = secondSSH.Port
	second.Fingerprint = secondSSH.Fingerprint
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 101, second, password, discover); err == nil {
		t.Fatal("first guest's password accepted on second guest")
	}
	check(1)
	if _, err = s.enrollDiscoveredLXC(ctx, "pve", "node", 101, second, secondPassword, discover); err != nil {
		t.Fatal(err)
	}
	check(2)
	stored, err = s.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range stored {
		want := password
		if item.Name == "second" {
			want = secondPassword
		}
		secret, err := s.readSecret(item)
		if err != nil || !bytes.Equal(secret, want) {
			t.Fatalf("wrong credential for %s", item.Name)
		}
		clear(secret)
	}
	if secondCommands.Load() != 1 {
		t.Fatalf("unexpected second guest Docker commands: %d", secondCommands.Load())
	}
}
