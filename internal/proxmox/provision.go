package proxmox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var userPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+$`)

// The administrative password is used only for a temporary, pinned HTTPS
// ticket. Neither password nor ticket is passed to the persistence callback.
func loginForSetup(ctx context.Context, h Host, username, password string) (*Client, error) {
	if err := h.validateEndpoint(); err != nil {
		return nil, err
	}
	if !userPattern.MatchString(username) || len(username) > 64 || password == "" || len(password) > 8192 {
		return nil, errors.New("enter a Proxmox username with realm (user@pam or user@pve) and password")
	}
	c := &Client{host: h, http: pinnedHTTP(h)}
	var login struct {
		Ticket  string          `json:"ticket"`
		CSRF    string          `json:"CSRFPreventionToken"`
		NeedTFA json.RawMessage `json:"NeedTFA"`
	}
	if err := c.call(ctx, "POST", "/access/ticket", url.Values{"username": {username}, "password": {password}}, &login); err != nil {
		return nil, fmt.Errorf("Proxmox login failed: %w", err)
	}
	if strings.Contains(login.Ticket, "!tfa!") || (len(login.NeedTFA) > 0 && string(login.NeedTFA) != "null" && string(login.NeedTFA) != "false" && string(login.NeedTFA) != "0") {
		return nil, errors.New("this login requires two-factor authentication; use Manual API token setup")
	}
	if !strings.HasPrefix(login.Ticket, "PVE:") || login.CSRF == "" || strings.ContainsAny(login.Ticket, "\r\n;") || strings.ContainsAny(login.CSRF, "\r\n") {
		return nil, errors.New("Proxmox returned no usable login ticket; use Manual API token setup")
	}
	c.ticket, c.csrf = login.Ticket, login.CSRF
	return c, nil
}

// Provision creates a new passwordless, uniquely named PVE service user and
// privilege-separated API token. Inventory permissions are inherited under
// /nodes and /vms; power permissions are granted solely at the IDs of LXCs
// discovered during onboarding (not all VMs or future guest IDs).
// An enrollment failure attempts to remove only the newly created resources.
func Provision(ctx context.Context, h Host, username, password string, save func(context.Context, Host, string) error) (err error) {
	c, err := loginForSetup(ctx, h, username, password)
	if err != nil {
		return err
	}
	nodes, err := c.Inventory(ctx)
	if err != nil {
		return fmt.Errorf("could not discover LXCs using the setup login: %w", err)
	}
	var ids []int
	seen := map[int]bool{}
	for _, n := range nodes {
		for _, l := range n.LXCs {
			if l.VMID < 100 || l.VMID > 999999999 {
				return errors.New("invalid LXC ID in Proxmox response")
			}
			if !seen[l.VMID] {
				ids = append(ids, l.VMID)
				seen[l.VMID] = true
			}
		}
	}
	var rnd [8]byte
	if _, err = rand.Read(rnd[:]); err != nil {
		return errors.New("could not generate service account name")
	}
	suffix := hex.EncodeToString(rnd[:])
	user := "proxbottom-" + suffix + "@pve"
	token := "proxbottom"
	auditRole := "ProxBottomAudit" + suffix
	powerRole := "ProxBottomPower" + suffix
	h.TokenID = user + "!" + token
	var created []string
	var ignored json.RawMessage
	// Detach cleanup from a canceled browser request. Known-created resources
	// are removed in reverse order; a failed/ambiguous creation is reported.
	defer func() {
		if err == nil {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		defer cancel()
		failed := false
		for i := len(created) - 1; i >= 0; i-- {
			if e := c.call(cleanupCtx, "DELETE", created[i], nil, &ignored); e != nil {
				failed = true
			}
		}
		if failed {
			err = fmt.Errorf("%w. Automatic cleanup was incomplete. Review user %s and roles %s / %s in Proxmox Permissions before retrying", err, user, auditRole, powerRole)
		} else {
			err = fmt.Errorf("%w. Newly created resources were cleaned up where confirmed; if connectivity was lost, verify that user %s and roles %s / %s are absent before retrying", err, user, auditRole, powerRole)
		}
	}()
	create := func(label, path, deletePath string, fields url.Values, out any) error {
		if e := c.call(ctx, "POST", path, fields, out); e != nil {
			return fmt.Errorf("%s: %w", label, e)
		}
		created = append(created, deletePath)
		return nil
	}
	// Use unique roles, never edit an existing role or account.
	if err = create("Create inventory role", "/access/roles", "/access/roles/"+auditRole, url.Values{"roleid": {auditRole}, "privs": {"Sys.Audit,VM.Audit"}}, &ignored); err != nil {
		return err
	}
	if err = create("Create LXC power role", "/access/roles", "/access/roles/"+powerRole, url.Values{"roleid": {powerRole}, "privs": {"VM.Audit,VM.PowerMgmt"}}, &ignored); err != nil {
		return err
	}
	if err = create("Create service user", "/access/users", "/access/users/"+user, url.Values{"userid": {user}, "enable": {"1"}, "comment": {"ProxBottom dedicated API service user (no password)"}}, &ignored); err != nil {
		return err
	}
	var result struct {
		ID     string `json:"full-tokenid"`
		Secret string `json:"value"`
	}
	tokenPath := "/access/users/" + user + "/token/" + token
	if err = create("Create API token", tokenPath, tokenPath, url.Values{"privsep": {"1"}, "comment": {"ProxBottom API connection"}}, &result); err != nil {
		return err
	}
	if result.ID != h.TokenID || !secretPattern.MatchString(result.Secret) {
		return errors.New("Proxmox did not return the expected token credentials")
	}
	grant := func(path, role string) error {
		// User and privilege-separated token must both have the grant.
		if e := c.call(ctx, "PUT", "/access/acl", url.Values{"path": {path}, "roles": {role}, "users": {user}, "tokens": {h.TokenID}, "propagate": {"1"}}, &ignored); e != nil {
			return fmt.Errorf("Grant %s on %s: %w", role, path, e)
		}
		return nil
	}
	if err = grant("/nodes", auditRole); err != nil {
		return err
	}
	if err = grant("/vms", auditRole); err != nil {
		return err
	}
	for _, id := range ids {
		if err = grant("/vms/"+strconv.Itoa(id), powerRole); err != nil {
			return err
		}
	}
	// The regular save path checks inventory with the new token and persists
	// only its encrypted secret. An error also triggers remote cleanup.
	if err = save(ctx, h, result.Secret); err != nil {
		return fmt.Errorf("Verify and save new API token: %w", err)
	}
	return nil
}
