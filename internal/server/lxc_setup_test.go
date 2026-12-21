package server

import (
	"strings"
	"testing"

	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/proxmox"
	"golang.org/x/crypto/ssh"
)

func TestPrepareLXCSetup(t *testing.T) {
	setups := newLXCSetups()
	in := proxmox.CreateLXC{VMID: 123, Start: true, RootPassword: "fixture"}
	op := hosts.Operation{Action: "install-tools", Packages: []string{"tailscale", "nano"}, Docker: true}
	j, err := setups.prepare("pve", "node", nil, &in, op)
	if err != nil {
		t.Fatal(err)
	}
	defer setups.discard(j)
	if !in.TUN || !in.Nesting || j.signer == nil {
		t.Fatal("missing automatic TUN, nesting or temporary key")
	}
	want := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(j.signer.PublicKey()))) + " " + j.comment
	if in.PublicKey != want || in.RootPassword != "fixture" {
		t.Fatal("bootstrap key or user login not preserved")
	}
	if j.status != "creating" {
		t.Fatal("installation started early")
	}
	if err := j.install(t.Context(), "192.0.2.1", "SHA256:invalid"); err == nil {
		t.Fatal("installed before creation")
	}
	in = proxmox.CreateLXC{VMID: 124, Start: true, PublicKey: want}
	j2, err := setups.prepare("pve", "node", nil, &in, hosts.Operation{Action: "install-tools", Packages: []string{"nano"}})
	if err != nil {
		t.Fatal(err)
	}
	defer setups.discard(j2)
	if in.TUN || in.Nesting || !strings.HasPrefix(in.PublicKey, want+"\n") || j2.id == j.id {
		t.Fatal("plain tools altered options or replaced user key")
	}
	in = proxmox.CreateLXC{Start: false, RootPassword: "fixture"}
	if _, err = setups.prepare("pve", "node", nil, &in, op); err == nil {
		t.Fatal("accepted stopped guest provisioning")
	}
}
