package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

type Address struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
}

// Addresses reads live LXC network interfaces through the existing API token.
// New and legacy Proxmox interface response formats are both supported.
func (c *Client) Addresses(ctx context.Context, node string, vmid int) ([]Address, error) {
	if !namePattern.MatchString(node) || vmid < 100 || vmid > 999999999 {
		return nil, errors.New("invalid LXC target")
	}
	var interfaces []struct {
		Name  string `json:"name"`
		Inet  string `json:"inet"`
		Inet6 string `json:"inet6"`
		IPs   []struct {
			Address string `json:"ip-address"`
		} `json:"ip-addresses"`
	}
	if err := c.call(ctx, "GET", fmt.Sprintf("/nodes/%s/lxc/%d/interfaces", node, vmid), nil, &interfaces); err != nil {
		return nil, err
	}
	out := []Address{}
	seen := map[string]bool{}
	for _, i := range interfaces {
		if i.Name == "lo" || i.Name == "docker0" || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		add := func(raw string) {
			ip := net.ParseIP(strings.SplitN(raw, "/", 2)[0])
			if ip == nil || !ip.IsGlobalUnicast() || seen[ip.String()] {
				return
			}
			seen[ip.String()] = true
			out = append(out, Address{Interface: i.Name, Address: ip.String()})
		}
		add(i.Inet)
		add(i.Inet6)
		for _, a := range i.IPs {
			add(a.Address)
		}
	}
	return out, nil
}
