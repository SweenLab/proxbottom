package proxmox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// An isolated TLS API simulator checks the actual HTTP methods, auth, form
// fields and scoped grants used by provisioning. It never contacts a real host.
type setupFixture struct {
	mu                        sync.Mutex
	t                         *testing.T
	tfa, failGrant            bool
	loginCount                int
	user, token, audit, power string
	grants, deleted           []string
	verifiedToken             bool
}

func (f *setupFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	p := strings.TrimPrefix(r.URL.Path, "/api2/json")
	reply := func(data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}
	reject := func(status int, why string) {
		f.t.Errorf("Unexpected request %s %s: %s", r.Method, p, why)
		w.WriteHeader(status)
	}
	if p == "/access/ticket" && r.Method == "POST" {
		f.loginCount++
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.FormValue("username") != "root@pam" || r.FormValue("password") != "fixture-login-password" {
			reject(401, "invalid login")
			return
		}
		if f.tfa {
			reply(map[string]any{"ticket": "PVE:!tfa!fixture", "NeedTFA": 1})
			return
		}
		reply(map[string]string{"ticket": "PVE:root@pam:fixture", "CSRFPreventionToken": "fixture-csrf"})
		return
	}
	admin := r.Header.Get("Cookie") == "PVEAuthCookie=PVE:root@pam:fixture" && r.Header.Get("Authorization") == ""
	token := f.token != "" && r.Header.Get("Authorization") == "PVEAPIToken="+f.token+"=fixture-secret" && r.Header.Get("Cookie") == ""
	manual := r.Header.Get("Authorization") == "PVEAPIToken=test@pve!preview=fixture-secret"
	if !admin && !token && !manual {
		reject(401, "invalid auth")
		return
	}
	if admin && r.Method != "GET" && r.Header.Get("CSRFPreventionToken") != "fixture-csrf" {
		reject(403, "missing CSRF")
		return
	}
	if r.Method == "GET" {
		if token {
			if len(f.grants) != 4 {
				reject(403, "token not fully granted")
				return
			}
			f.verifiedToken = true
		}
		switch p {
		case "/nodes":
			reply([]Node{{Name: "fixture", Status: "online"}, {Name: "offline", Status: "offline"}})
		case "/nodes/fixture/lxc":
			reply([]LXC{{VMID: 100, Name: "test-lxc", Status: "running"}, {VMID: 105, Name: "second-lxc", Status: "stopped"}})
		case "/nodes/fixture/lxc/100/interfaces":
			reply([]map[string]any{{"name": "eth0", "inet": "10.10.10.100/24"}, {"name": "tailscale0", "ip-addresses": []map[string]string{{"ip-address": "100.106.25.100"}}}})
		default:
			reject(404, "unrecognized read")
		}
		return
	}
	if !admin {
		reject(403, "mutation without setup ticket")
		return
	}
	switch {
	case r.Method == "POST" && p == "/access/roles":
		role := r.FormValue("roleid")
		switch r.FormValue("privs") {
		case "Sys.Audit,VM.Audit":
			if !strings.HasPrefix(role, "ProxBottomAudit") || f.audit != "" {
				reject(400, "invalid audit role")
				return
			}
			f.audit = role
		case "VM.Audit,VM.PowerMgmt":
			if !strings.HasPrefix(role, "ProxBottomPower") || f.power != "" {
				reject(400, "invalid power role")
				return
			}
			f.power = role
		default:
			reject(400, "unexpected role privileges")
			return
		}
		reply(nil)
	case r.Method == "POST" && p == "/access/users":
		user := r.FormValue("userid")
		if !strings.HasPrefix(user, "proxbottom-") || !strings.HasSuffix(user, "@pve") || r.FormValue("password") != "" || r.FormValue("enable") != "1" || f.user != "" {
			reject(400, "invalid dedicated user")
			return
		}
		f.user = user
		reply(nil)
	case r.Method == "POST" && p == "/access/users/"+f.user+"/token/proxbottom":
		if r.FormValue("privsep") != "1" || f.token != "" {
			reject(400, "token must be privilege-separated")
			return
		}
		f.token = f.user + "!proxbottom"
		reply(map[string]string{"full-tokenid": f.token, "value": "fixture-secret"})
	case r.Method == "PUT" && p == "/access/acl":
		path, role := r.FormValue("path"), r.FormValue("roles")
		if r.FormValue("users") != f.user || r.FormValue("tokens") != f.token || r.FormValue("propagate") != "1" {
			reject(400, "invalid ACL subject")
			return
		}
		if !((path == "/nodes" || path == "/vms") && role == f.audit) && !((path == "/vms/100" || path == "/vms/105") && role == f.power) {
			reject(403, "unexpected ACL scope")
			return
		}
		if f.failGrant && path == "/vms/100" {
			w.WriteHeader(403)
			return
		}
		f.grants = append(f.grants, path)
		reply(nil)
	case r.Method == "DELETE":
		f.deleted = append(f.deleted, p)
		switch p {
		case "/access/users/" + f.user + "/token/proxbottom", "/access/users/" + f.user, "/access/roles/" + f.power, "/access/roles/" + f.audit:
			reply(nil)
		default:
			reject(400, "cleanup of unknown resource")
		}
	default:
		reject(404, "unrecognized mutation")
	}
}
func newSetupFixture(t *testing.T) (*setupFixture, *httptest.Server, Host) {
	t.Helper()
	f := &setupFixture{t: t}
	s := httptest.NewTLSServer(f)
	t.Cleanup(s.Close)
	addr, portStr, err := net.SplitHostPort(s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		t.Fatal(err)
	}
	return f, s, Host{Name: "fixture", Address: addr, Port: port, Fingerprint: fingerprint(s.Certificate().Raw)}
}
func TestProvision(t *testing.T) {
	for _, scenario := range []string{"success", "tfa", "bad pin", "grant denied", "save failed"} {
		t.Run(scenario, func(t *testing.T) {
			f, _, h := newSetupFixture(t)
			f.tfa = scenario == "tfa"
			f.failGrant = scenario == "grant denied"
			if scenario == "bad pin" {
				h.Fingerprint = strings.Repeat("00", 32)
			}
			saved := false
			err := Provision(context.Background(), h, "root@pam", "fixture-login-password", func(ctx context.Context, h Host, secret string) error {
				saved = true
				if !strings.HasPrefix(h.TokenID, "proxbottom-") || secret != "fixture-secret" {
					t.Fatal("wrong credential saved")
				}
				c, err := New(h, secret)
				if err != nil {
					return err
				}
				if _, err = c.Inventory(ctx); err != nil {
					return err
				}
				if scenario == "save failed" {
					return errors.New("simulated persistence failure")
				}
				return nil
			})
			f.mu.Lock()
			defer f.mu.Unlock()
			if scenario == "success" {
				if err != nil || !saved || !f.verifiedToken || len(f.deleted) != 0 || strings.Join(f.grants, ",") != "/nodes,/vms,/vms/100,/vms/105" {
					t.Fatalf("unexpected successful result: %v, grants %v, cleanup %v", err, f.grants, f.deleted)
				}
			} else {
				if err == nil {
					t.Fatal("expected error")
				}
				if saved != (scenario == "save failed") {
					t.Fatal("unexpected save")
				}
				if scenario == "bad pin" && f.loginCount != 0 {
					t.Fatal("credentials sent before certificate verification")
				}
				if scenario == "tfa" && (!strings.Contains(err.Error(), "two-factor") || f.user != "") {
					t.Fatal("TFA should stop before mutation")
				}
				if scenario == "grant denied" || scenario == "save failed" {
					want := []string{"/access/users/" + f.user + "/token/proxbottom", "/access/users/" + f.user, "/access/roles/" + f.power, "/access/roles/" + f.audit}
					if strings.Join(f.deleted, ",") != strings.Join(want, ",") {
						t.Fatalf("cleanup %v want %v", f.deleted, want)
					}
				}
			}
		})
	}
}
func TestBrowserPVEAutoFixture(t *testing.T) {
	if os.Getenv("PROXBOTTOM_PVE_UI_FIXTURE") != "1" {
		t.Skip("isolated UI fixture")
	}
	_, s, h := newSetupFixture(t)
	_, m, hm := newSetupFixture(t)
	fmt.Printf("AUTO %s fingerprint=%s\nMANUAL %s fingerprint=%s\n", s.URL, h.Fingerprint, m.URL, hm.Fingerprint)
	time.Sleep(8 * time.Minute)
}
