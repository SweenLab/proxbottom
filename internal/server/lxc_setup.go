package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/proxmox"
	"golang.org/x/crypto/ssh"
)

// A setup is deliberately short-lived and in memory. The freshly created guest
// gets a unique bootstrap public key; the private key and temporary API session
// are never persisted. No package installation runs before SSH identity is verified.
type lxcSetup struct {
	mu                              sync.Mutex
	id, server, node, comment, upid string
	vmid                            int
	client                          *proxmox.Client
	signer                          ssh.Signer
	op                              hosts.Operation
	status, stage, problem, warning string
	steps                           []lxcSetupStep
}

const (
	setupCreate  = "Creating LXC"
	setupVerify  = "Waiting for guest SSH verification"
	setupConnect = "Connecting to guest"
	setupCleanup = "Removing temporary SSH key"
)

type lxcSetupStep struct {
	Label  string `json:"label"`
	Status string `json:"status"`
}
type lxcSetupView struct {
	Status    string            `json:"status"`
	Stage     string            `json:"stage,omitempty"`
	Error     string            `json:"error,omitempty"`
	Warning   string            `json:"warning,omitempty"`
	Addresses []proxmox.Address `json:"addresses"`
	Steps     []lxcSetupStep    `json:"steps"`
}
type lxcSetups struct {
	mu   sync.Mutex
	jobs map[string]*lxcSetup
}

func newLXCSetups() *lxcSetups { return &lxcSetups{jobs: make(map[string]*lxcSetup)} }

func (s *lxcSetups) prepare(server, node string, client *proxmox.Client, in *proxmox.CreateLXC, op hosts.Operation) (*lxcSetup, error) {
	if err := op.Validate(); err != nil {
		return nil, err
	}
	if !in.Start {
		return nil, errors.New("start the new LXC to complete guest setup")
	}
	if op.AllowRootSSHLogin && in.RootPassword == "" {
		return nil, errors.New("provide a root password to enable root SSH password login")
	}
	if in.RootPassword == "" && strings.TrimSpace(in.PublicKey) == "" {
		return nil, errors.New("provide your own root password or SSH public key for future guest access")
	}
	if op.Docker {
		in.Nesting = true
	}
	for _, p := range op.Packages {
		if p == "tailscale" {
			in.TUN = true
			in.Nesting = true
		}
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	id := hex.EncodeToString(raw[:])
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		return nil, err
	}
	j := &lxcSetup{id: id, server: server, node: node, vmid: in.VMID, client: client, signer: signer, op: op, status: "creating", stage: setupCreate, comment: "proxbottom-bootstrap-" + id}
	j.steps = []lxcSetupStep{{setupCreate, "running"}, {setupVerify, "pending"}, {setupConnect, "pending"}}
	for _, step := range op.MaintenanceStages() {
		j.steps = append(j.steps, lxcSetupStep{step.Label, "pending"})
	}
	j.steps = append(j.steps, lxcSetupStep{setupCleanup, "pending"})
	in.PublicKey = strings.TrimSpace(strings.TrimSpace(in.PublicKey) + "\n" + strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))) + " " + j.comment)
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.jobs) >= 32 {
		return nil, errors.New("too many active setup sessions; try again later")
	}
	s.jobs[id] = j
	// Expire unused credentials and status. An installation already underway
	// retains its local signer until the bounded operation ends.
	time.AfterFunc(60*time.Minute, func() {
		s.mu.Lock()
		delete(s.jobs, id)
		s.mu.Unlock()
		j.mu.Lock()
		j.signer = nil
		j.client = nil
		j.mu.Unlock()
	})
	return j, nil
}
func (s *lxcSetups) discard(j *lxcSetup) {
	s.mu.Lock()
	delete(s.jobs, j.id)
	s.mu.Unlock()
	j.mu.Lock()
	j.client = nil
	j.signer = nil
	j.mu.Unlock()
}
func (s *lxcSetups) find(r *http.Request) *lxcSetup {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[r.PathValue("id")]
	if j == nil || j.server != r.PathValue("name") || j.node != r.PathValue("node") {
		return nil
	}
	return j
}
func (j *lxcSetup) created(upid string) {
	j.mu.Lock()
	j.upid = upid
	c := j.client
	j.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				j.fail("Could not confirm LXC creation before timeout. Check Proxmox before retrying.")
				return
			case <-ticker.C:
			}
			task, err := c.Task(ctx, j.node, upid)
			if err != nil {
				j.fail("Could not confirm creation: " + err.Error())
				return
			}
			if task.Status != "stopped" {
				continue
			}
			if task.ExitStatus != "OK" {
				j.fail("LXC creation failed: " + task.ExitStatus)
				return
			}
			j.mu.Lock()
			j.status = "waiting"
			j.beginStepLocked(setupVerify, "waiting")
			j.mu.Unlock()
			return
		}
	}()
}

// The installer invokes progress just before executing each command. A new
// step proves the previous command returned successfully; no estimates needed.
// These helpers are called with the setup mutex held.
func (j *lxcSetup) finishStepLocked(status string) {
	for i := range j.steps {
		if j.steps[i].Status == "running" || j.steps[i].Status == "waiting" {
			j.steps[i].Status = status
		}
	}
}

func (j *lxcSetup) beginStepLocked(label, status string) {
	j.finishStepLocked("success")
	j.stage = label
	for i := range j.steps {
		if j.steps[i].Label == label {
			j.steps[i].Status = status
			return
		}
	}
}

func (j *lxcSetup) skipPendingLocked() {
	for i := range j.steps {
		if j.steps[i].Status == "pending" {
			j.steps[i].Status = "skipped"
		}
	}
}

func (j *lxcSetup) fail(problem string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status = "failed"
	j.finishStepLocked("failed")
	j.skipPendingLocked()
	j.problem = problem
	j.signer = nil
	j.client = nil
}
func (j *lxcSetup) view(ctx context.Context) lxcSetupView {
	j.mu.Lock()
	v := lxcSetupView{Status: j.status, Stage: j.stage, Error: j.problem, Warning: j.warning, Addresses: []proxmox.Address{}, Steps: append([]lxcSetupStep(nil), j.steps...)}
	c := j.client
	j.mu.Unlock()
	if v.Status == "waiting" && c != nil {
		if addresses, err := c.Addresses(ctx, j.node, j.vmid); err == nil {
			v.Addresses = addresses
		}
	}
	return v
}
func (j *lxcSetup) install(ctx context.Context, address, pin string) error {
	j.mu.Lock()
	if j.status != "waiting" || j.client == nil || j.signer == nil {
		j.mu.Unlock()
		return errors.New("setup is not ready or has expired")
	}
	c, signer := j.client, j.signer
	j.mu.Unlock()
	h := hosts.Host{Name: "setup-" + j.id, Address: address, Port: 22, Username: "root", Fingerprint: pin, Auth: "key"}
	if err := h.Validate(); err != nil {
		return err
	}
	ip := net.ParseIP(address)
	if ip == nil || !ip.IsGlobalUnicast() {
		return errors.New("choose an address currently reported by the new guest")
	}
	addresses, err := c.Addresses(ctx, j.node, j.vmid)
	if err != nil {
		return errors.New("could not verify current guest addresses")
	}
	found := false
	for _, a := range addresses {
		if candidate := net.ParseIP(a.Address); candidate != nil && candidate.Equal(ip) {
			found = true
			break
		}
	}
	if !found {
		return errors.New("guest address changed; refresh the setup options")
	}
	j.mu.Lock()
	if j.status != "waiting" || j.signer == nil {
		j.mu.Unlock()
		return errors.New("setup already started or expired")
	}
	j.status = "installing"
	j.beginStepLocked(setupConnect, "running")
	j.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 32*time.Minute)
		defer cancel()
		auth := ssh.PublicKeys(signer)
		err := hosts.Operate(ctx, h, auth, hosts.MaintenanceProject, hosts.ComposeContext{}, j.op, func(step hosts.UpdateStage) {
			j.mu.Lock()
			j.beginStepLocked(step.Label, "running")
			j.mu.Unlock()
		})
		j.mu.Lock()
		if err != nil {
			j.finishStepLocked("failed")
			j.problem = err.Error()
		}
		j.beginStepLocked(setupCleanup, "running")
		j.mu.Unlock()
		cleanupErr := hosts.RemoveBootstrapKey(context.Background(), h, auth, signer.PublicKey())
		j.mu.Lock()
		defer j.mu.Unlock()
		j.signer = nil
		j.client = nil
		if cleanupErr != nil {
			j.finishStepLocked("warning")
			j.warning = "Could not remove temporary public key " + j.comment + "; remove that entry from /root/.ssh/authorized_keys if present. Its private key has been discarded."
		} else {
			j.finishStepLocked("success")
		}
		if err != nil {
			j.status = "failed"
			j.skipPendingLocked()
			j.stage = "Guest setup failed"
			return
		}
		j.status = "complete"
		j.stage = "Guest setup completed"
	}()
	return nil
}
func (s *lxcSetups) register(register func(string, http.HandlerFunc)) {
	const path = "/api/proxmox/{name}/nodes/{node}/setup/{id}"
	register("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		j := s.find(r)
		if j == nil {
			fail(w, 404, "setup session unavailable; check the created guest before retrying")
			return
		}
		writeJSON(w, 200, j.view(r.Context()))
	})
	register("DELETE "+path, func(w http.ResponseWriter, r *http.Request) {
		j := s.find(r)
		if j == nil {
			fail(w, 404, "setup session unavailable")
			return
		}
		j.mu.Lock()
		if j.status != "waiting" {
			j.mu.Unlock()
			fail(w, 409, "setup is not waiting")
			return
		}
		j.status = "skipped"
		j.finishStepLocked("skipped")
		j.skipPendingLocked()
		j.stage = "Guest setup skipped"
		j.signer, j.client = nil, nil
		j.warning = "Temporary private key discarded. Remove public key " + j.comment + " from /root/.ssh/authorized_keys if present."
		j.mu.Unlock()
		writeJSON(w, 200, j.view(r.Context()))
	})

	register("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		j := s.find(r)
		if j == nil {
			fail(w, 404, "setup session unavailable")
			return
		}
		var in struct {
			Address     string `json:"address"`
			Fingerprint string `json:"fingerprint"`
			Verified    bool   `json:"verified"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Verified {
			fail(w, 400, "verify the new guest's SSH fingerprint first")
			return
		}
		if err := j.install(r.Context(), in.Address, in.Fingerprint); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 202, map[string]bool{"ok": true})
	})
}
