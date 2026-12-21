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
