package server

import (
	"context"
	"github.com/SweenLab/proxbottom/internal/hosts"
	"github.com/SweenLab/proxbottom/internal/proxmox"
	"net/http"
	"strconv"
	"time"
)

func registerPVE(register func(string, http.HandlerFunc), s hosts.Store) {
	setups := newLXCSetups()
	setups.register(register)
	register("GET /api/proxmox", func(w http.ResponseWriter, r *http.Request) {
		rows, err := s.ListPVE(r.Context())
		if err != nil {
			fail(w, 500, "could not load Proxmox hosts")
			return
		}
		writeJSON(w, 200, rows)
	})
	register("POST /api/proxmox/probe", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Address string `json:"address"`
			Port    int    `json:"port"`
		}
		if !decode(w, r, &in) {
			return
		}
		pin, err := proxmox.Observe(r.Context(), in.Address, in.Port)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]string{"fingerprint": pin})
	})
	register("POST /api/proxmox", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			proxmox.Host
			Secret   string `json:"secret"`
			Verified bool   `json:"verified"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Verified {
			fail(w, 400, "verify the TLS certificate fingerprint first")
			return
		}
		if err := s.AddPVE(r.Context(), in.Host, in.Secret); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 201, map[string]bool{"ok": true})
	})
	register("POST /api/proxmox/automatic", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			proxmox.Host
			Username  string `json:"username"`
			Password  string `json:"password"`
			Verified  bool   `json:"verified"`
			Confirmed bool   `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Verified || !in.Confirmed {
			fail(w, 400, "Verify the Proxmox certificate and approve automatic credential creation first")
			return
		}
		if in.TokenID != "" {
			fail(w, 400, "Automatic setup generates its own API token")
			return
		}
		var exists int
		if err := s.DB.QueryRowContext(r.Context(), "SELECT EXISTS(SELECT 1 FROM proxmox_hosts WHERE name=? OR (address=? AND port=?))", in.Name, in.Address, in.Port).Scan(&exists); err != nil {
			fail(w, 500, "Could not check existing Proxmox connections")
			return
		}
		if exists != 0 {
			fail(w, 400, "Proxmox connection already exists")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		if err := proxmox.Provision(ctx, in.Host, in.Username, in.Password, s.AddPVE); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 201, map[string]bool{"ok": true})
	})
	register("DELETE /api/proxmox/{name}", func(w http.ResponseWriter, r *http.Request) {
		if err := s.RemovePVE(r.Context(), r.PathValue("name")); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})
	register("GET /api/proxmox/{name}/links", func(w http.ResponseWriter, r *http.Request) {
		links, err := s.PVELinks(r.Context(), r.PathValue("name"))
		if err != nil {
			fail(w, 400, "could not load LXC links")
			return
		}
		writeJSON(w, 200, links)
	})
	register("PUT /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/link", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			SSHHost string `json:"ssh_host"`
		}
		if !decode(w, r, &in) {
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil || vmid < 100 || vmid > 999999999 {
			fail(w, 400, "invalid LXC ID")
			return
		}
		if err = s.SetPVELink(r.Context(), r.PathValue("name"), r.PathValue("node"), vmid, in.SSHHost); err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, map[string]bool{"ok": true})
	})

	register("POST /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/connect-docker", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			hosts.Host
			Password string `json:"password"`
			Verified bool   `json:"verified"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Verified {
			fail(w, 400, "Verify the SSH fingerprint before authenticating")
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil || vmid < 100 || vmid > 999999999 {
			fail(w, 400, "invalid LXC ID")
			return
		}
		pw := []byte(in.Password)
		defer clear(pw)
		inv, err := s.EnrollDiscoveredLXC(r.Context(), r.PathValue("name"), r.PathValue("node"), vmid, in.Host, pw)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 201, inv)
	})

	withClient := func(handler func(http.ResponseWriter, *http.Request, *proxmox.Client)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			c, err := s.PVEClient(r.Context(), r.PathValue("name"))
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
			handler(w, r, c)
		}
	}
	register("POST /api/proxmox/{name}/nodes/{node}/create-options", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var auth proxmox.Credentials
		if !decode(w, r, &auth) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		client, err := c.WithCredentials(ctx, auth)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		out, err := client.CreateOptions(ctx, r.PathValue("node"))
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, out)
	}))
	register("POST /api/proxmox/{name}/nodes/{node}/lxc", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var in struct {
			proxmox.Credentials
			proxmox.CreateLXC
			Tools             *hosts.Operation `json:"tools,omitempty"`
			AllowRootSSHLogin bool             `json:"allow_root_ssh_login,omitempty"`
			Confirmed         bool             `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "confirm LXC creation")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
		defer cancel()
		client, err := c.WithCredentials(ctx, in.Credentials)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		var setup *lxcSetup
		if in.Tools != nil || in.AllowRootSSHLogin {
			op := hosts.Operation{Action: "install-tools"}
			if in.Tools != nil {
				op = *in.Tools
			}
			op.AllowRootSSHLogin = in.AllowRootSSHLogin
			if op.Action != "install-tools" {
				fail(w, 400, "invalid setup tools operation")
				return
			}
			setup, err = setups.prepare(r.PathValue("name"), r.PathValue("node"), client, &in.CreateLXC, op)
			if err != nil {
				fail(w, 400, err.Error())
				return
			}
		}
		out, err := client.CreateGuest(ctx, r.PathValue("node"), in.CreateLXC)
		if err != nil {
			if setup != nil {
				setups.discard(setup)
			}
			fail(w, 400, err.Error())
			return
		}
		if setup != nil {
			out.SetupID = setup.id
			setup.created(out.UPID)
		}
		writeJSON(w, 202, out)
	}))
	register("POST /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/backup-options", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var auth proxmox.Credentials
		if !decode(w, r, &auth) {
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil {
			fail(w, 400, "invalid LXC ID")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		client, err := c.WithCredentials(ctx, auth)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		out, err := client.BackupOptions(ctx, r.PathValue("node"), vmid)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 200, out)
	}))
	register("POST /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/backup", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var in struct {
			proxmox.Credentials
			proxmox.BackupRequest
			Confirmed bool `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "confirm backup action")
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil {
			fail(w, 400, "invalid LXC ID")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		client, err := c.WithCredentials(ctx, in.Credentials)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		out, err := client.Backup(ctx, r.PathValue("node"), vmid, in.BackupRequest)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		writeJSON(w, 202, out)
	}))
	register("GET /api/proxmox/{name}/inventory", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		inv, err := c.Inventory(r.Context())
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, inv)
	}))
	register("GET /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/addresses", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil {
			fail(w, 400, "invalid LXC ID")
			return
		}
		addresses, err := c.Addresses(r.Context(), r.PathValue("node"), vmid)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, 200, addresses)
	}))
	register("POST /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/action", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var in struct {
			Action    string `json:"action"`
			Confirmed bool   `json:"confirmed"`
		}
		if !decode(w, r, &in) {
			return
		}
		if !in.Confirmed {
			fail(w, 400, "confirm the LXC action first")
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil {
			fail(w, 400, "invalid LXC ID")
			return
		}
		upid, err := c.Action(r.Context(), r.PathValue("node"), vmid, in.Action)
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		writeJSON(w, 202, map[string]string{"upid": upid})
	}))
	register("POST /api/proxmox/{name}/nodes/{node}/lxc/{vmid}/delete", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		var in struct {
			proxmox.Credentials
			Hostname    string `json:"hostname"`
			ConfirmVMID string `json:"confirm_vmid"`
		}
		if !decode(w, r, &in) {
			return
		}
		vmid, err := strconv.Atoi(r.PathValue("vmid"))
		if err != nil || vmid < 100 || vmid > 999999999 || in.ConfirmVMID != strconv.Itoa(vmid) || in.Hostname == "" {
			fail(w, 400, "type the exact LXC ID to confirm deletion")
			return
		}
		node, name := r.PathValue("node"), r.PathValue("name")
		ctx, cancel := context.WithTimeout(r.Context(), 55*time.Second)
		defer cancel()
		client, err := c.WithCredentials(ctx, in.Credentials)
		if err != nil {
			fail(w, 400, err.Error())
			return
		}
		deletion, err := s.BeginLXCDeletion(ctx, name, node, vmid)
		if err != nil {
			fail(w, 409, err.Error())
			return
		}
		upid, err := client.DeleteGuest(ctx, node, vmid, in.Hostname)
		// Persist the task or release the reservation even if the browser leaves.
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer saveCancel()
		if err != nil {
			if e := s.CancelLXCDeletion(saveCtx, deletion); e != nil {
				fail(w, 500, "Could not release pending LXC deletion; check Proxmox before retrying")
				return
			}
			fail(w, 400, err.Error())
			return
		}
		if err := s.SaveLXCDeletionTask(saveCtx, deletion, upid); err != nil {
			fail(w, 500, "Deletion was submitted, but tracking could not be saved. Check Proxmox before retrying.")
			return
		}
		deletion.UPID = upid
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			defer cancel()
			s.TrackLXCDeletion(ctx, deletion, client)
		}()
		writeJSON(w, 202, map[string]string{"upid": upid})
	}))
	register("GET /api/proxmox/{name}/nodes/{node}/task", withClient(func(w http.ResponseWriter, r *http.Request, c *proxmox.Client) {
		status, err := c.Task(r.Context(), r.PathValue("node"), r.URL.Query().Get("upid"))
		if err != nil {
			fail(w, 502, err.Error())
			return
		}
		if err := s.FinishLXCDeletion(r.Context(), r.PathValue("name"), r.PathValue("node"), r.URL.Query().Get("upid"), status); err != nil {
			fail(w, 500, "Could not finalize local Docker connection cleanup; check the Proxmox task")
			return
		}
		writeJSON(w, 200, status)
	}))
}
