package hosts

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
)

const listCommand = "docker ps -a --no-trunc --format '{{.ID}}'"
const inspectCommand = `docker inspect --type container --format '{"id":{{json .Id}},"name":{{json .Name}},"image":{{json .Config.Image}},"state":{{json .State.Status}},"ports":{{json .NetworkSettings.Ports}},"health":{{with index .State "Health"}}{{json .Status}}{{else}}null{{end}},"project":{{with index .Config "Labels"}}{{json (index . "com.docker.compose.project")}}{{else}}null{{end}},"service":{{with index .Config "Labels"}}{{json (index . "com.docker.compose.service")}}{{else}}null{{end}},"working_dir":{{with index .Config "Labels"}}{{json (index . "com.docker.compose.project.working_dir")}}{{else}}null{{end}},"config_files":{{with index .Config "Labels"}}{{json (index . "com.docker.compose.project.config_files")}}{{else}}null{{end}},"environment_file":{{with index .Config "Labels"}}{{json (index . "com.docker.compose.project.environment_file")}}{{else}}null{{end}}}'`
const maxContainers = 2048
const maxOutput = 8 << 20

var containerID = regexp.MustCompile(`^[a-f0-9]{64}$`)
var projectPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

type ComposeContext struct {
	Source          string   `json:"source"`
	WorkingDir      string   `json:"working_dir"`
	ConfigFiles     []string `json:"config_files"`
	EnvFiles        []string `json:"env_files,omitempty"`
	EnvContextKnown bool     `json:"env_context_known"`
	Profiles        []string `json:"profiles,omitempty"`
}

func validPath(p string) bool {
	return len(p) <= 4096 && path.IsAbs(p) && !strings.ContainsFunc(p, unicode.IsControl)
}

func (c ComposeContext) Valid() bool {
	if !validPath(c.WorkingDir) || len(c.ConfigFiles) == 0 || len(c.ConfigFiles) > 64 || len(c.EnvFiles) > 64 || len(c.Profiles) > 64 {
		return false
	}
	for _, p := range c.ConfigFiles {
		if !validPath(p) {
			return false
		}
	}
	for _, p := range c.EnvFiles {
		if !validPath(p) {
			return false
		}
	}
	for _, p := range c.Profiles {
		if !profilePattern.MatchString(p) {
			return false
		}
	}
	return true
}

type PortBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string `json:"HostPort"`
}

type Container struct {
	Ports           map[string][]PortBinding `json:"ports,omitempty"`
	ID              string                   `json:"id"`
	Name            string                   `json:"name"`
	Image           string                   `json:"image"`
	State           string                   `json:"state"`
	Health          string                   `json:"health,omitempty"`
	Project         string                   `json:"project,omitempty"`
	Service         string                   `json:"service,omitempty"`
	WorkingDir      string                   `json:"-"`
	ConfigFiles     string                   `json:"-"`
	EnvironmentFile string                   `json:"-"`
}

type Stack struct {
	Project    string          `json:"project"`
	Containers []Container     `json:"containers"`
	Context    *ComposeContext `json:"context,omitempty"`
	Warning    string          `json:"warning,omitempty"`
}

type Inventory struct {
	Host         string      `json:"host"`
	Stacks       []Stack     `json:"stacks"`
	Standalone   []Container `json:"standalone"`
	DiscoveredAt time.Time   `json:"discovered_at"`
}

type cappedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("remote output exceeds discovery limit")
	}
	return b.Buffer.Write(p)
}

// Discover connects only to the specified host and executes the two fixed,
// read-only Docker inspection commands. No shell fragments come from host labels.
func connect(ctx context.Context, h Host, auth ssh.AuthMethod) (*ssh.Client, func(), error) {
	if err := h.Validate(); err != nil {
		return nil, nil, err
	}
	address := net.JoinHostPort(h.Address, strconv.Itoa(h.Port))
	dialer := net.Dialer{Timeout: 10 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to SSH: %w", err)
	}

	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })

	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	pinMismatch := false
	config := &ssh.ClientConfig{
		User: h.Username,
		Auth: []ssh.AuthMethod{auth},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if subtle.ConstantTimeCompare([]byte(ssh.FingerprintSHA256(key)), []byte(h.Fingerprint)) != 1 {
				pinMismatch = true
				return errors.New("SSH host fingerprint mismatch")
			}
			return nil
		},
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		stop()
		_ = conn.Close()
		if pinMismatch {
			return nil, nil, errors.New("SSH host fingerprint mismatch; verify host identity independently before proceeding")
		}
		return nil, nil, errors.New("SSH handshake or authentication failed; verify SSH access and credentials")
	}
	client := ssh.NewClient(c, chans, reqs)

	_ = conn.SetDeadline(time.Time{})
	return client, func() { stop(); _ = client.Close(); _ = conn.Close() }, nil
}

func Discover(ctx context.Context, h Host, auth ssh.AuthMethod, overrides map[string]ComposeContext) (Inventory, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, closeClient, err := connect(ctx, h, auth)
	if err != nil {
		return Inventory{}, err
	}
	defer closeClient()
	run := func(command string) ([]byte, error) {
		session, err := client.NewSession()
		if err != nil {
			return nil, errors.New("could not open SSH session")
		}
		defer session.Close()
		out := &cappedBuffer{limit: maxOutput}
		stderr := &cappedBuffer{limit: 64 << 10}
		session.Stdout, session.Stderr = out, stderr
		if err := session.Run(command); err != nil {
			return nil, errors.New("remote Docker inspection failed; verify Docker access and retry")
		}
		return out.Bytes(), nil
	}
	idsRaw, err := run(listCommand)
	if err != nil {
		return Inventory{}, err
	}
	ids := strings.Fields(string(idsRaw))
	if len(ids) > maxContainers {
		return Inventory{}, errors.New("too many containers for a single discovery")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !containerID.MatchString(id) || seen[id] {
			return Inventory{}, errors.New("unexpected Docker container ID output")
		}
		seen[id] = true
	}
	containers := []Container{}
	for i := 0; i < len(ids); i += 32 {
		batch := ids[i:min(i+32, len(ids))]
		raw, err := run(inspectCommand + " " + strings.Join(batch, " "))
		if err != nil {
			return Inventory{}, err
		}
		want := map[string]bool{}
		for _, id := range batch {
			want[id] = true
		}
		for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
			var wire struct {
				Container
				WorkingDir      string `json:"working_dir"`
				ConfigFiles     string `json:"config_files"`
				EnvironmentFile string `json:"environment_file"`
			}
			if err := json.Unmarshal(line, &wire); err != nil || !want[wire.ID] {
				return Inventory{}, errors.New("unexpected Docker inspection response")
			}
			item := wire.Container
			item.WorkingDir, item.ConfigFiles, item.EnvironmentFile = wire.WorkingDir, wire.ConfigFiles, wire.EnvironmentFile
			delete(want, item.ID)
			item.Name = strings.TrimPrefix(item.Name, "/")
			containers = append(containers, item)
		}
		if len(want) > 0 {
			return Inventory{}, errors.New("incomplete inspection; retry discovery")
		}
	}
	inventory := group(h.Name, containers, overrides)
	inventory.DiscoveredAt = time.Now().UTC()
	return inventory, nil
}

func splitFiles(raw string) []string {
	if raw == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func contextFrom(c Container) ComposeContext {
	return ComposeContext{
		Source: "discovered", WorkingDir: c.WorkingDir, ConfigFiles: splitFiles(c.ConfigFiles),
		EnvFiles: splitFiles(c.EnvironmentFile), EnvContextKnown: c.EnvironmentFile != "",
	}
}

func sameContext(a, b ComposeContext) bool {
	return a.WorkingDir == b.WorkingDir && slices.Equal(a.ConfigFiles, b.ConfigFiles) && slices.Equal(a.EnvFiles, b.EnvFiles) && a.EnvContextKnown == b.EnvContextKnown
}

func group(host string, containers []Container, overrides map[string]ComposeContext) Inventory {
	result := Inventory{Host: host, Stacks: []Stack{}, Standalone: []Container{}}
	projects := map[string][]Container{}
	for _, c := range containers {
		if !projectPattern.MatchString(c.Project) || c.Service == "" {
			result.Standalone = append(result.Standalone, c)
			continue
		}
		projects[c.Project] = append(projects[c.Project], c)
	}
	for p := range overrides {
		if _, ok := projects[p]; !ok {
			projects[p] = []Container{}
		}
	}
	names := make([]string, 0, len(projects))
	for p := range projects {
		names = append(names, p)
	}
	slices.Sort(names)
	for _, p := range names {
		items := projects[p]
		stack := Stack{Project: p, Containers: items}
		if manual, ok := overrides[p]; ok {
			stack.Context = &manual
			if len(items) == 0 {
				stack.Warning = "Manual project; no matching containers found."
			}
		} else {
			c := contextFrom(items[0])
			valid := c.Valid()
			for _, item := range items[1:] {
				if !sameContext(c, contextFrom(item)) {
					valid = false
				}
			}
			if valid {
				stack.Context = &c
				stack.Warning = "Paths are inferred from container metadata; verify before updates."
			} else {
				stack.Warning = "Missing or inconsistent Compose context; add a manual path."
			}
		}
		if stack.Context != nil && !stack.Context.EnvContextKnown {
			if stack.Warning != "" {
				stack.Warning += " "
			}
			stack.Warning += "Environment-file context is unconfirmed."
		}
		result.Stacks = append(result.Stacks, stack)
	}
	return result
}
