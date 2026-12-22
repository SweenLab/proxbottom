package proxmox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (c *Client) WithCredentials(ctx context.Context, auth Credentials) (*Client, error) {
	if auth.Username == "" && auth.Password == "" {
		return c, nil
	}
	return loginForSetup(ctx, c.host, auth.Username, auth.Password)
}

type Storage struct {
	Name    string `json:"storage"`
	Content string `json:"content"`
	Active  int    `json:"active"`
	Enabled int    `json:"enabled"`
}

func (s Storage) supports(t string) bool {
	for _, v := range strings.Split(s.Content, ",") {
		if v == t {
			return s.Active != 0 && s.Enabled != 0
		}
	}
	return false
}

type Template struct {
	Volume string `json:"volid"`
}
type Bridge struct {
	Name string `json:"iface"`
	Type string `json:"type"`
}
type CreateOptions struct {
	VMID        int        `json:"vmid"`
	RootStorage []string   `json:"root_storage"`
	Templates   []Template `json:"templates"`
	Bridges     []string   `json:"bridges"`
}

func (c *Client) storages(ctx context.Context, node string) ([]Storage, error) {
	if !namePattern.MatchString(node) {
		return nil, errors.New("invalid node")
	}
	var rows []Storage
	err := c.call(ctx, "GET", "/nodes/"+node+"/storage", url.Values{"enabled": {"1"}}, &rows)
	return rows, err
}
func (c *Client) CreateOptions(ctx context.Context, node string) (CreateOptions, error) {
	o := CreateOptions{RootStorage: []string{}, Templates: []Template{}, Bridges: []string{}}
	stores, e := c.storages(ctx, node)
	if e != nil {
		return o, e
	}
	var id json.RawMessage
	if e = c.call(ctx, "GET", "/cluster/nextid", nil, &id); e != nil {
		return o, e
	}
	o.VMID, e = strconv.Atoi(strings.Trim(string(id), "\""))
	if e != nil {
		return o, errors.New("invalid next LXC ID")
	}
	for _, s := range stores {
		if !namePattern.MatchString(s.Name) {
			continue
		}
		if s.supports("rootdir") {
			o.RootStorage = append(o.RootStorage, s.Name)
		}
		if s.supports("vztmpl") {
			var ts []Template
			if e = c.call(ctx, "GET", "/nodes/"+node+"/storage/"+s.Name+"/content", url.Values{"content": {"vztmpl"}}, &ts); e != nil {
				return o, e
			}
			for _, t := range ts {
				if templatePattern.MatchString(t.Volume) {
					o.Templates = append(o.Templates, t)
				}
			}
		}
	}
	var bridges []Bridge
	if e = c.call(ctx, "GET", "/nodes/"+node+"/network", nil, &bridges); e != nil {
		return o, e
	}
	for _, b := range bridges {
		if namePattern.MatchString(b.Name) && (b.Type == "bridge" || b.Type == "OVSBridge") {
			o.Bridges = append(o.Bridges, b.Name)
		}
	}
	return o, nil
}

var templatePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*:vztmpl/[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var tagPattern = regexp.MustCompile(`^\+?[A-Za-z0-9_][A-Za-z0-9_+.-]*$`)
var hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var autoToken = regexp.MustCompile(`^proxbottom-([a-f0-9]{16})@pve!proxbottom$`)

type CreateLXC struct {
	VMID         int    `json:"vmid"`
	Hostname     string `json:"hostname"`
	Tags         string `json:"tags,omitempty"`
	Template     string `json:"template"`
	Storage      string `json:"storage"`
	Disk         int    `json:"disk"`
	Cores        int    `json:"cores"`
	Memory       int    `json:"memory"`
	Swap         int    `json:"swap"`
	Bridge       string `json:"bridge"`
	IP           string `json:"ip"`
	Gateway      string `json:"gateway"`
	MTU          int    `json:"mtu"`
	RootPassword string `json:"root_password"`
	PublicKey    string `json:"public_key"`
	Unprivileged bool   `json:"unprivileged"`
	Nesting      bool   `json:"nesting"`
	Start        bool   `json:"start"`
	OnBoot       bool   `json:"onboot"`
	GrantPower   bool   `json:"grant_power"`
	// TUN is derived from the approved tool selection, never arbitrary device input.
	TUN bool `json:"-"`
}
type TaskResult struct {
	UPID    string `json:"upid"`
	Warning string `json:"warning,omitempty"`
	SetupID string `json:"setup_id,omitempty"`
}

func yes(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
func (in CreateLXC) params() (url.Values, error) {
	if in.VMID < 100 || in.VMID > 999999999 || !hostnamePattern.MatchString(in.Hostname) || !templatePattern.MatchString(in.Template) || !namePattern.MatchString(in.Storage) || !namePattern.MatchString(in.Bridge) {
		return nil, errors.New("invalid ID, hostname, storage, template or bridge")
	}
	if in.Disk < 5 {
		return nil, errors.New("minimum root disk size is 5 GiB")
	}
	if in.Disk > 100000 || in.Cores < 1 || in.Cores > 256 || in.Memory < 128 || in.Memory > 1048576 || in.Swap < 0 || in.Swap > 1048576 || (in.MTU != 0 && (in.MTU < 576 || in.MTU > 65520)) {
		return nil, errors.New("invalid resource allocation")
	}
	if in.RootPassword == "" && strings.TrimSpace(in.PublicKey) == "" {
		return nil, errors.New("provide a root password or SSH public key")
	}
	if len(in.RootPassword) > 1024 || len(in.PublicKey) > 16384 {
		return nil, errors.New("credential too long")
	}
	network := "name=eth0,bridge=" + in.Bridge + ",ip=" + in.IP
	if in.IP != "dhcp" {
		ip, _, e := net.ParseCIDR(in.IP)
		if e != nil || ip.To4() == nil {
			return nil, errors.New("enter DHCP or an IPv4 address with CIDR")
		}
		if in.Gateway != "" {
			if ip := net.ParseIP(in.Gateway); ip == nil || ip.To4() == nil {
				return nil, errors.New("invalid IPv4 gateway")
			}
			network += ",gw=" + in.Gateway
		}
	} else if in.Gateway != "" {
		return nil, errors.New("DHCP does not need a gateway")
	}
	if in.MTU > 0 {
		network += ",mtu=" + strconv.Itoa(in.MTU)
	}
	p := url.Values{"vmid": {strconv.Itoa(in.VMID)}, "hostname": {in.Hostname}, "ostemplate": {in.Template}, "rootfs": {in.Storage + ":" + strconv.Itoa(in.Disk)}, "cores": {strconv.Itoa(in.Cores)}, "memory": {strconv.Itoa(in.Memory)}, "swap": {strconv.Itoa(in.Swap)}, "net0": {network}, "unprivileged": {yes(in.Unprivileged)}, "start": {yes(in.Start)}, "onboot": {yes(in.OnBoot)}}
	if len(in.Tags) > 4096 {
		return nil, errors.New("tag list too long")
	}
	tags := []string{}
	seen := map[string]bool{}
	for _, raw := range strings.FieldsFunc(in.Tags, func(r rune) bool { return r == ',' || r == ';' }) {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if !tagPattern.MatchString(tag) {
			return nil, errors.New("invalid tag; separate tags with commas or semicolons and use valid Proxmox tag characters")
		}
		if !seen[tag] {
			tags = append(tags, tag)
			seen[tag] = true
		}
	}
	if len(tags) > 0 {
		p.Set("tags", strings.Join(tags, ";"))
	}
	if in.Nesting || in.TUN {
		features := "nesting=1"
		if in.Unprivileged {
			features += ",keyctl=1"
		}
		p.Set("features", features)
	}
	if in.TUN {
		p.Set("dev0", "/dev/net/tun")
	}
	if in.RootPassword != "" {
		p.Set("password", in.RootPassword)
	}
	if strings.TrimSpace(in.PublicKey) != "" {
		p.Set("ssh-public-keys", strings.TrimSpace(in.PublicKey))
	}
	return p, nil
}
func (c *Client) CreateGuest(ctx context.Context, node string, in CreateLXC) (TaskResult, error) {
	var r TaskResult
	if !namePattern.MatchString(node) {
		return r, errors.New("invalid node")
	}
	p, e := in.params()
	if e != nil {
		return r, e
	}
	if e = c.call(ctx, "POST", "/nodes/"+node+"/lxc", p, &r.UPID); e != nil {
		return r, e
	}
	if !strings.HasPrefix(r.UPID, "UPID:"+node+":") {
		return r, errors.New("unexpected task ID; inspect Proxmox before retrying")
	}
	if in.GrantPower {
		parts := autoToken.FindStringSubmatch(c.host.TokenID)
		if len(parts) == 2 {
			// Grant only after a successful LXC creation. A failed create must
			// never change permissions on an existing guest with the same ID.
			r.Warning = "Power access will be granted after successful creation. If unavailable, review the new LXC's permissions in Proxmox."
			go func(upid string, vmid int, role string) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				ticker := time.NewTicker(2 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
					task, err := c.Task(ctx, node, upid)
					if err != nil {
						log.Print("ProxBottom: could not verify new LXC task for power grant")
						return
					}
					if task.Status != "stopped" {
						continue
					}
					if task.ExitStatus != "OK" {
						return
					}
					if err := c.assertGuest(ctx, node, vmid); err != nil {
						return
					}
					var ignored json.RawMessage
					if err = c.call(ctx, "PUT", "/access/acl", url.Values{"path": {"/vms/" + strconv.Itoa(vmid)}, "roles": {role}, "users": {strings.Split(c.host.TokenID, "!")[0]}, "tokens": {c.host.TokenID}, "propagate": {"1"}}, &ignored); err != nil {
						log.Print("ProxBottom: new LXC power grant failed")
					}
					return
				}
			}(r.UPID, in.VMID, "ProxBottomPower"+parts[1])
		} else {
			r.Warning = "Creation was submitted. Ensure the saved API token has power permissions for this guest."
		}
	}
	return r, nil
}

type BackupJob struct {
	ID       string          `json:"id"`
	Node     string          `json:"node"`
	VMID     json.RawMessage `json:"vmid"`
	Storage  string          `json:"storage"`
	Schedule string          `json:"schedule"`
	Mode     string          `json:"mode"`
	Enabled  int             `json:"enabled"`
	Comment  string          `json:"comment"`
}
type BackupOptions struct {
	Storage []string    `json:"storage"`
	Jobs    []BackupJob `json:"jobs"`
}

func (c *Client) assertGuest(ctx context.Context, node string, id int) error {
	if !namePattern.MatchString(node) || id < 100 || id > 999999999 {
		return errors.New("invalid LXC target")
	}
	var guest json.RawMessage
	return c.call(ctx, "GET", fmt.Sprintf("/nodes/%s/lxc/%d/config", node, id), nil, &guest)
}
func (c *Client) BackupOptions(ctx context.Context, node string, id int) (BackupOptions, error) {
	out := BackupOptions{Storage: []string{}, Jobs: []BackupJob{}}
	if e := c.assertGuest(ctx, node, id); e != nil {
		return out, e
	}
	stores, e := c.storages(ctx, node)
	if e != nil {
		return out, e
	}
	for _, s := range stores {
		if s.supports("backup") && namePattern.MatchString(s.Name) {
			out.Storage = append(out.Storage, s.Name)
		}
	}
	var jobs []BackupJob
	if e = c.call(ctx, "GET", "/cluster/backup", nil, &jobs); e != nil {
		return out, e
	}
	for _, j := range jobs {
		if j.owned(node, id) {
			out.Jobs = append(out.Jobs, j)
		}
	}
	return out, nil
}

var backupID = regexp.MustCompile(`^proxbottom-[a-f0-9]{16}$`)

func (j BackupJob) owned(node string, id int) bool {
	return backupID.MatchString(j.ID) && j.Comment == "ProxBottom managed LXC backup" && j.Node == node && strings.Trim(string(j.VMID), "\"") == strconv.Itoa(id)
}

type BackupRequest struct {
	Action  string `json:"action"`
	Storage string `json:"storage"`
	Mode    string `json:"mode"`
	Days    []int  `json:"days"`
	Time    string `json:"time"`
	JobID   string `json:"job_id"`
}

var timePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (in BackupRequest) calendar() (string, error) {
	if !timePattern.MatchString(in.Time) {
		return "", errors.New("invalid backup time")
	}
	if len(in.Days) == 0 {
		return in.Time, nil
	}
	names := []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}
	seen := map[int]bool{}
	days := []string{}
	for _, d := range in.Days {
		if d < 0 || d > 6 || seen[d] {
			return "", errors.New("invalid backup days")
		}
		seen[d] = true
		days = append(days, names[d])
	}
	return strings.Join(days, ",") + " " + in.Time, nil
}
func (c *Client) Backup(ctx context.Context, node string, id int, in BackupRequest) (TaskResult, error) {
	var out TaskResult
	if e := c.assertGuest(ctx, node, id); e != nil {
		return out, e
	}
	var ignored json.RawMessage
	if in.Action == "delete" {
		if !backupID.MatchString(in.JobID) {
			return out, errors.New("invalid managed backup job ID")
		}
		var job BackupJob
		p := "/cluster/backup/" + in.JobID
		if e := c.call(ctx, "GET", p, nil, &job); e != nil {
			return out, e
		}
		// Read-job may omit id, but the queried path identifies it.
		job.ID = in.JobID
		if !job.owned(node, id) {
			return out, errors.New("refusing to modify unrelated backup job")
		}
		return out, c.call(ctx, "DELETE", p, nil, &ignored)
	}
	if !namePattern.MatchString(in.Storage) || (in.Mode != "snapshot" && in.Mode != "suspend" && in.Mode != "stop") {
		return out, errors.New("invalid backup storage or mode")
	}
	p := url.Values{"vmid": {strconv.Itoa(id)}, "storage": {in.Storage}, "mode": {in.Mode}}
	switch in.Action {
	case "run":
		if e := c.call(ctx, "POST", "/nodes/"+node+"/vzdump", p, &out.UPID); e != nil {
			return out, e
		}
		if !strings.HasPrefix(out.UPID, "UPID:"+node+":") {
			return out, errors.New("unexpected backup task ID; inspect Proxmox")
		}
	case "schedule":
		schedule, e := in.calendar()
		if e != nil {
			return out, e
		}
		var rnd [8]byte
		if _, e = rand.Read(rnd[:]); e != nil {
			return out, e
		}
		p.Set("id", "proxbottom-"+hex.EncodeToString(rnd[:]))
		p.Set("node", node)
		p.Set("schedule", schedule)
		p.Set("enabled", "1")
		p.Set("comment", "ProxBottom managed LXC backup")
		if e = c.call(ctx, "POST", "/cluster/backup", p, &ignored); e != nil {
			return out, e
		}
	default:
		return out, errors.New("invalid backup action")
	}
	return out, nil
}
