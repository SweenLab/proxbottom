package hosts

import (
	"context"
	"errors"
	"golang.org/x/crypto/ssh"
	"strings"
	"testing"
)

func TestComposeOperations(t *testing.T) {
	c := ComposeContext{WorkingDir: "/opt/demo", ConfigFiles: []string{"/opt/demo/compose.yaml"}, Source: "manual", EnvContextKnown: true}
	prefix, _ := composePrefix("demo", c)
	for action, command := range map[string]string{"up": "up -d --wait --wait-timeout 120", "down": "down", "stop": "stop", "start": "start", "restart": "restart"} {
		t.Run(action, func(t *testing.T) {
			key := randomSigner(t)
			h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
				if cmd != prefix+" config --quiet" && cmd != prefix+" "+command {
					t.Errorf("unexpected operation %s", cmd)
					return nil, errors.New("bad command")
				}
				return nil, nil
			})
			if e := Operate(context.Background(), h, ssh.PublicKeys(key), "demo", c, Operation{Action: action}, func(UpdateStage) {}); e != nil || calls.Load() != 2 {
				t.Fatalf("operation: %v, %d calls", e, calls.Load())
			}
		})
	}
	if (Operation{Action: "install-tools", Packages: []string{"curl; rm -rf /"}}).Validate() == nil {
		t.Fatal("arbitrary package accepted")
	}
}
func TestMaintenanceOperations(t *testing.T) {
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if !strings.Contains(cmd, "id -u") || !strings.Contains(cmd, "debian|ubuntu") {
			t.Error("missing root/OS guard")
		}
		if strings.Contains(cmd, "apt-get upgrade -y") || strings.HasSuffix(cmd, "apt-get update") || strings.HasSuffix(cmd, "export DEBIAN_FRONTEND=noninteractive\n") {
			return nil, nil
		}
		return nil, errors.New("unexpected command")
	})
	if e := Operate(context.Background(), h, ssh.PublicKeys(key), MaintenanceProject, ComposeContext{}, Operation{Action: "os-update"}, func(UpdateStage) {}); e != nil || calls.Load() != 3 {
		t.Fatalf("maintenance %v, %d calls", e, calls.Load())
	}
}

func TestOptionalTailscaleInstallation(t *testing.T) {
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if strings.HasSuffix(cmd, "apt-get update") || strings.HasSuffix(cmd, "export DEBIAN_FRONTEND=noninteractive\n") {
			return nil, nil
		}
		if strings.Contains(cmd, "pkgs.tailscale.com/stable/") && strings.Contains(cmd, "apt-get install -y tailscale") && !strings.Contains(cmd, "tailscale up") {
			return nil, nil
		}
		return nil, errors.New("unexpected command")
	})
	if e := Operate(context.Background(), h, ssh.PublicKeys(key), MaintenanceProject, ComposeContext{}, Operation{Action: "install-tools", Packages: []string{"tailscale"}}, func(UpdateStage) {}); e != nil || calls.Load() != 3 {
		t.Fatalf("optional Tailscale install: %v, %d calls", e, calls.Load())
	}
}

func TestTailscalePreferences(t *testing.T) {
	sshEnabled, dnsEnabled := true, false
	o := Operation{Action: "install-tools", Packages: []string{"tailscale"}, TailscaleSSH: &sshEnabled, TailscaleAcceptDNS: &dnsEnabled}
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if strings.Contains(cmd, "tailscale set") {
			if !strings.Contains(cmd, "test -c /dev/net/tun") || !strings.Contains(cmd, "tailscale set --ssh=true --accept-dns=false") {
				t.Errorf("wrong preference command: %s", cmd)
			}
			return nil, nil
		}
		if strings.HasSuffix(cmd, "apt-get update") || strings.HasSuffix(cmd, "export DEBIAN_FRONTEND=noninteractive\n") || strings.Contains(cmd, "apt-get install -y tailscale") {
			return nil, nil
		}
		return nil, errors.New("unexpected command")
	})
	if e := Operate(context.Background(), h, ssh.PublicKeys(key), MaintenanceProject, ComposeContext{}, o, func(UpdateStage) {}); e != nil || calls.Load() != 4 {
		t.Fatalf("configuration %v, calls %d", e, calls.Load())
	}
	o.Packages = []string{"curl"}
	if o.Validate() == nil {
		t.Fatal("preferences accepted without Tailscale")
	}
	o.Packages = []string{"tailscale"}
	o.TailscaleAcceptDNS = nil
	if o.Validate() == nil {
		t.Fatal("partial preferences accepted")
	}
}

func TestInstallToolProgress(t *testing.T) {
	o := Operation{Action: "install-tools", Packages: []string{"nano", "curl", "jq"}}
	plan := o.MaintenanceStages()
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if strings.HasSuffix(cmd, "apt-get install -y curl") {
			return nil, errors.New("fixture install failed")
		}
		if strings.HasSuffix(cmd, "apt-get install -y jq") {
			t.Error("ran a later tool after failure")
		}
		return nil, nil
	})
	var got []UpdateStage
	err := Operate(t.Context(), h, ssh.PublicKeys(key), MaintenanceProject, ComposeContext{}, o, func(s UpdateStage) {
		got = append(got, s)
	})
	if err == nil || !strings.Contains(err.Error(), "Installing curl failed") || calls.Load() != 4 {
		t.Fatalf("expected failure at curl: %v, calls %d", err, calls.Load())
	}
	if len(got) != 4 || len(plan) != 5 || plan[4].Label != "Installing jq" {
		t.Fatalf("wrong plan or progress: %v / %v", plan, got)
	}
	for i, s := range got {
		if s != plan[i] {
			t.Fatalf("progress diverges from plan: %v vs %v", s, plan[i])
		}
	}
}

func TestRootSSHLoginOnly(t *testing.T) {
	o := Operation{Action: "install-tools", AllowRootSSHLogin: true}
	plan := o.MaintenanceStages()
	if len(plan) != 2 || plan[1].Label != "Enabling root SSH password login" {
		t.Fatalf("unexpected root login plan: %v", plan)
	}
	key := randomSigner(t)
	h, _, calls := sshFixture(t, randomSigner(t), key.PublicKey(), nil, func(cmd string) ([]byte, error) {
		if strings.Contains(cmd, "apt-get update") || strings.Contains(cmd, "apt-get install") {
			t.Error("root-only setup attempted package installation")
			return nil, errors.New("unexpected package installation")
		}
		if strings.Contains(cmd, "PermitRootLogin") {
			for _, part := range []string{"Match User root", "PasswordAuthentication yes", "sshd -t -f", "sshd -T -f", "systemctl reload ssh", "mv -f \"$backup\" \"$config\""} {
				if !strings.Contains(cmd, part) {
					t.Errorf("missing root SSH configuration safeguard: %s", part)
				}
			}
		}
		return nil, nil
	})
	if err := Operate(t.Context(), h, ssh.PublicKeys(key), MaintenanceProject, ComposeContext{}, o, func(UpdateStage) {}); err != nil || calls.Load() != 2 {
		t.Fatalf("root-only setup: %v, calls %d", err, calls.Load())
	}
}
