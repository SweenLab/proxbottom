// Package proxmox provides a small, explicitly scoped Proxmox VE API client.
package proxmox

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Host struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	Port        int    `json:"port"`
	TokenID     string `json:"token_id"`
	Fingerprint string `json:"fingerprint"`
}
type LXC struct {
	VMID   int     `json:"vmid"`
	Name   string  `json:"name"`
	Status string  `json:"status"`
	CPUs   float64 `json:"cpus"`
	Mem    int64   `json:"mem"`
	MaxMem int64   `json:"maxmem"`
}
type Node struct {
	Name   string `json:"node"`
	Status string `json:"status"`
	LXCs   []LXC  `json:"lxcs"`
}
type Task struct {
	Status     string `json:"status"`
	ExitStatus string `json:"exitstatus,omitempty"`
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)
var tokenPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+@[a-zA-Z0-9_.-]+![a-zA-Z0-9_.-]+$`)
var secretPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{8,256}$`)

func checkAddress(address string, port int) error {
	if port < 1 || port > 65535 || (net.ParseIP(address) == nil && !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`).MatchString(address)) {
		return errors.New("invalid Proxmox address or port")
	}
	return nil
}
func parsePin(s string) ([]byte, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ":", "")
	p, e := hex.DecodeString(s)
	if e != nil || len(p) != 32 {
		return nil, errors.New("provide the complete SHA256 certificate fingerprint")
	}
	return p, nil
}
func (h Host) validateEndpoint() error {
	if !namePattern.MatchString(h.Name) {
		return errors.New("invalid Proxmox host name")
	}

	if err := checkAddress(h.Address, h.Port); err != nil {
		return err
	}
	_, err := parsePin(h.Fingerprint)
	return err
}
func (h Host) Validate() error {
	if err := h.validateEndpoint(); err != nil {
		return err
	}
	if !tokenPattern.MatchString(h.TokenID) {
		return errors.New("invalid API token ID (user@realm!token)")
	}
	return nil
}
func fingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	hexstr := strings.ToUpper(hex.EncodeToString(sum[:]))
	part := make([]string, 32)
	for i := range part {
		part[i] = hexstr[i*2 : i*2+2]
	}
	return strings.Join(part, ":")
}

// Observe performs TLS only; no credentials are transmitted. The caller must verify
// the fingerprint with a trusted source before enrolling.
func Observe(ctx context.Context, address string, port int) (string, error) {
	if err := checkAddress(address, port); err != nil {
		return "", err
	}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 8 * time.Second}, Config: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(address, strconv.Itoa(port)))
	if err != nil {
		return "", errors.New("could not observe Proxmox TLS certificate")
	}
	defer c.Close()
	certs := c.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", errors.New("no certificate received")
	}
	return fingerprint(certs[0].Raw), nil
}

type Client struct {
	host   Host
	secret string
	ticket string
	csrf   string
	http   *http.Client
}

func New(h Host, secret string) (*Client, error) {
	if err := h.Validate(); err != nil {
		return nil, err
	}
	if !secretPattern.MatchString(secret) {
		return nil, errors.New("invalid API token secret")
	}
	return &Client{host: h, secret: secret, http: pinnedHTTP(h)}, nil
}

func pinnedHTTP(h Host) *http.Client {
	pin, _ := parsePin(h.Fingerprint)
	// Pin the complete independently verified leaf certificate. No fallback to
	// trusting arbitrary self-signed certificates. Reject redirects entirely.
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("missing certificate")
		}
		cert := cs.PeerCertificates[0]
		sum := sha256.Sum256(cert.Raw)
		if subtle.ConstantTimeCompare(sum[:], pin) != 1 {
			return errors.New("Proxmox certificate fingerprint changed")
		}
		now := time.Now()
		if now.Before(cert.NotBefore) || now.After(cert.NotAfter) {
			return errors.New("Proxmox certificate expired or not yet valid")
		}
		return nil
	}}, DialContext: (&net.Dialer{Timeout: 8 * time.Second}).DialContext, DisableKeepAlives: true}
	return &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func (c *Client) call(ctx context.Context, method, path string, params url.Values, out any) error {
	u := url.URL{Scheme: "https", Host: net.JoinHostPort(c.host.Address, strconv.Itoa(c.host.Port)), Path: "/api2/json" + path}
	var body io.Reader
	if params != nil {
		if method == "GET" {
			u.RawQuery = params.Encode()
		} else {
			body = strings.NewReader(params.Encode())
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return err
	}
	if c.ticket != "" {
		req.AddCookie(&http.Cookie{Name: "PVEAuthCookie", Value: c.ticket})
		if method != "GET" {
			req.Header.Set("CSRFPreventionToken", c.csrf)
		}
	} else if c.secret != "" {
		req.Header.Set("Authorization", "PVEAPIToken="+c.host.TokenID+"="+c.secret)
	}
	if params != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New("Proxmox connection failed; check address, certificate and connectivity")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("Proxmox returned HTTP %d; check privileges and target state", res.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if err != nil || len(raw) > 4<<20 {
		return errors.New("Proxmox response too large or unreadable")
	}
	var wrapper struct {
		Data json.RawMessage `json:"data"`
	}
	if err = json.Unmarshal(raw, &wrapper); err != nil || len(wrapper.Data) == 0 {
		return errors.New("invalid Proxmox response")
	}
	if err = json.Unmarshal(wrapper.Data, out); err != nil {
		return errors.New("unexpected Proxmox response")
	}
	return nil
}
func (c *Client) Inventory(ctx context.Context) ([]Node, error) {
	nodes := []Node{}
	if err := c.call(ctx, "GET", "/nodes", nil, &nodes); err != nil {
		return nil, err
	}
	if len(nodes) > 128 {
		return nil, errors.New("too many nodes")
	}
	for i := range nodes {
		n := &nodes[i]
		n.LXCs = []LXC{}
		if !namePattern.MatchString(n.Name) {
			return nil, errors.New("invalid node in Proxmox response")
		}
		if n.Status != "online" {
			continue
		}
		if err := c.call(ctx, "GET", "/nodes/"+n.Name+"/lxc", nil, &n.LXCs); err != nil {
			return nil, err
		}
	}
	return nodes, nil
}
func (c *Client) Action(ctx context.Context, node string, vmid int, action string) (string, error) {
	if !namePattern.MatchString(node) || vmid < 100 || vmid > 999999999 {
		return "", errors.New("invalid LXC target")
	}
	switch action {
	case "start", "shutdown", "reboot":
	default:
		return "", errors.New("unsupported LXC action")
	}
	// Do not use stop or force. Proxmox returns a task ID, not completion.
	var upid string
	err := c.call(ctx, "POST", fmt.Sprintf("/nodes/%s/lxc/%d/status/%s", node, vmid, action), url.Values{}, &upid)
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(upid, "UPID:"+node+":") || len(upid) > 512 {
		return "", errors.New("Proxmox returned an unexpected task ID; inspect the target")
	}
	return upid, nil
}

// DeleteGuest only destroys a stopped LXC whose current name matches the
// confirmed target. Proxmox also enforces stop/protection/lock checks itself.
func (c *Client) DeleteGuest(ctx context.Context, node string, vmid int, hostname string) (string, error) {
	if !namePattern.MatchString(node) || vmid < 100 || vmid > 999999999 || hostname == "" {
		return "", errors.New("invalid LXC target")
	}
	var guests []LXC
	if err := c.call(ctx, "GET", "/nodes/"+node+"/lxc", nil, &guests); err != nil {
		return "", err
	}
	found := false
	for _, guest := range guests {
		if guest.VMID == vmid {
			if guest.Name != hostname {
				return "", errors.New("LXC hostname changed; refresh inventory before deleting")
			}
			if guest.Status != "stopped" {
				return "", errors.New("shut down the LXC before deleting it")
			}
			found = true
			break
		}
	}
	if !found {
		return "", errors.New("LXC not found; refresh inventory before deleting")
	}
	// No force, purge, skiplock or unreferenced disk deletion. Proxmox
	// retains backup archives and unrelated storage.
	var upid string
	if err := c.call(ctx, "DELETE", fmt.Sprintf("/nodes/%s/lxc/%d", node, vmid), nil, &upid); err != nil {
		return "", err
	}
	if !strings.HasPrefix(upid, "UPID:"+node+":") || len(upid) > 512 || strings.ContainsAny(upid, "/\\?#\r\n") {
		return "", errors.New("Proxmox returned an unexpected task ID; inspect the target before retrying")
	}
	return upid, nil
}

func (c *Client) Task(ctx context.Context, node, upid string) (Task, error) {
	var t Task
	if !namePattern.MatchString(node) || !strings.HasPrefix(upid, "UPID:"+node+":") || len(upid) > 512 || strings.ContainsAny(upid, "/\\?#\r\n") {
		return t, errors.New("invalid task ID")
	}
	err := c.call(ctx, "GET", "/nodes/"+node+"/tasks/"+upid+"/status", nil, &t)
	return t, err
}
