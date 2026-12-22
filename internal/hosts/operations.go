package hosts

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const MaintenanceProject = "@host"

type Operation struct {
	Action             string   `json:"action"`
	AllowRootSSHLogin  bool     `json:"-"` // Only set by the new-LXC setup endpoint.
	Packages           []string `json:"packages,omitempty"`
	Docker             bool     `json:"docker,omitempty"`
	TailscaleSSH       *bool    `json:"tailscale_ssh,omitempty"`
	TailscaleAcceptDNS *bool    `json:"tailscale_accept_dns,omitempty"`
}

var packageChoices = map[string]string{"curl": "curl", "wget": "wget", "git": "git", "nano": "nano", "jq": "jq", "unzip": "unzip", "ping": "iputils-ping", "ssh": "openssh-server", "sudo": "sudo", "python": "python3 python3-pip python3-venv", "tailscale": "tailscale"}

func (o Operation) Validate() error {
	switch o.Action {
	case "up", "down", "start", "stop", "restart", "os-update":
		if len(o.Packages) != 0 || o.Docker || o.AllowRootSSHLogin || o.TailscaleSSH != nil || o.TailscaleAcceptDNS != nil {
			return errors.New("unexpected package settings")
		}
	case "install-tools":
		if len(o.Packages) == 0 && !o.Docker && !o.AllowRootSSHLogin {
			return errors.New("select at least one tool")
		}
		seen := map[string]bool{}
		for _, p := range o.Packages {
			if packageChoices[p] == "" || seen[p] {
				return errors.New("unsupported or duplicate tool")
			}
			seen[p] = true
		}
		if (o.TailscaleSSH != nil || o.TailscaleAcceptDNS != nil) && (!seen["tailscale"] || o.TailscaleSSH == nil || o.TailscaleAcceptDNS == nil) {
			return errors.New("select Tailscale and provide both Tailscale preferences")
		}
	default:
		return errors.New("unsupported operation")
	}
	return nil
}
func (o Operation) Maintenance() bool { return o.Action == "os-update" || o.Action == "install-tools" }

// Operate executes only enumerated Compose or guest maintenance operations.
// No arbitrary command, environment argument or output is accepted or persisted.
func Operate(ctx context.Context, h Host, auth ssh.AuthMethod, project string, c ComposeContext, o Operation, progress func(UpdateStage)) error {
	if err := o.Validate(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	client, cleanup, err := connect(ctx, h, auth)
	if err != nil {
		return err
	}
	defer cleanup()
	run := func(label, display, cmd string) error {
		progress(UpdateStage{Label: label, Command: display})
		session, err := client.NewSession()
		if err != nil {
			return errors.New("could not open SSH session")
		}
		defer session.Close()
		if err := session.Run(cmd); err != nil {
			return fmt.Errorf("%s failed; inspect the guest before retrying", label)
		}
		return nil
	}
	if !o.Maintenance() {
		prefix, err := composePrefix(project, c)
		if err != nil {
			return err
		}
		if err := run("Validating Compose configuration", "docker compose config --quiet", prefix+" config --quiet"); err != nil {
			return err
		}
		commands := map[string]string{"up": "up -d --wait --wait-timeout 120", "down": "down", "start": "start", "stop": "stop", "restart": "restart"}
		command := commands[o.Action]
		return run("Compose "+o.Action, "docker compose "+command, prefix+" "+command)
	}
	for _, step := range maintenanceSteps(o) {
		if err := run(step.Label, step.Command, step.script); err != nil {
			return err
		}
	}
	return nil
}

type maintenanceStep struct {
	UpdateStage
	script string
}

// MaintenanceStages returns the secret-free plan in the exact execution order.
func (o Operation) MaintenanceStages() []UpdateStage {
	if o.Validate() != nil || !o.Maintenance() {
		return nil
	}
	steps := maintenanceSteps(o)
	result := make([]UpdateStage, 0, len(steps))
	for _, step := range steps {
		result = append(result, step.UpdateStage)
	}
	return result
}

func maintenanceSteps(o Operation) []maintenanceStep {
	var steps []maintenanceStep
	add := func(label, display, script string) {
		steps = append(steps, maintenanceStep{UpdateStage{Label: label, Command: display}, script})
	}
	// Require root, supported Debian/Ubuntu and apt; never inject sudo passwords.
	const guard = `set -eu
[ "$(id -u)" = 0 ] || exit 1
. /etc/os-release
case "$ID" in debian|ubuntu) ;; *) exit 1 ;; esac
command -v apt-get >/dev/null
export DEBIAN_FRONTEND=noninteractive
`
	add("Checking guest operating system and permissions", "Check Debian/Ubuntu and root access", guard)
	if o.AllowRootSSHLogin {
		add("Enabling root SSH password login", "Validate and reload OpenSSH configuration", guard+rootSSHLoginScript)
		if len(o.Packages) == 0 && !o.Docker {
			return steps
		}
	}
	add("Refreshing package lists", "apt-get update", guard+"apt-get update")
	if o.Action == "os-update" {
		add("Upgrading OS packages", "apt-get upgrade -y", guard+"apt-get upgrade -y")
		return steps
	}
	if len(o.Packages) > 0 {
		tailscale := false
		for _, p := range o.Packages {
			if p == "tailscale" {
				tailscale = true
				continue
			}
			name := p
			switch p {
			case "ssh":
				name = "OpenSSH server"
			case "python":
				name = "Python 3"
			}
			command := "apt-get install -y " + packageChoices[p]
			add("Installing "+name, command, guard+command)
		}
		if tailscale {
			// Install only; the user enrolls the guest in their own tailnet separately.
			const setup = `if command -v tailscale >/dev/null 2>&1; then exit 0; fi
case "${VERSION_CODENAME:-}" in ''|*[!a-z0-9-]*) exit 1 ;; esac
if ! apt-cache show tailscale >/dev/null 2>&1; then
  [ ! -e /etc/apt/sources.list.d/tailscale.list ] && [ ! -e /usr/share/keyrings/tailscale-archive-keyring.gpg ] || exit 1
  apt-get install -y ca-certificates curl
  install -d -m 0755 /usr/share/keyrings
  key=$(mktemp); list=$(mktemp)
  trap 'rm -f "$key" "$list"' EXIT
  curl -fsSL "https://pkgs.tailscale.com/stable/$ID/$VERSION_CODENAME.noarmor.gpg" -o "$key"
  curl -fsSL "https://pkgs.tailscale.com/stable/$ID/$VERSION_CODENAME.tailscale-keyring.list" -o "$list"
  install -m 0644 "$key" /usr/share/keyrings/tailscale-archive-keyring.gpg
  install -m 0644 "$list" /etc/apt/sources.list.d/tailscale.list
  apt-get update
fi
apt-get install -y tailscale
tailscale version
`
			add("Installing Tailscale", "Install Tailscale from its signed apt repository", guard+setup)
			if o.TailscaleSSH != nil {
				flags := "--ssh=" + strconv.FormatBool(*o.TailscaleSSH) + " --accept-dns=" + strconv.FormatBool(*o.TailscaleAcceptDNS)
				add("Configuring Tailscale preferences", "tailscale set "+flags, guard+"test -c /dev/net/tun\n tailscale set "+flags)
			}
		}
	}
	if o.Docker {
		// Install from the official signed apt repository, never curl | shell.
		const dockerSetup = `if command -v docker >/dev/null 2>&1 && docker compose version >/dev/null 2>&1; then exit 0; fi
# An existing Docker installation/repository is never replaced.
if command -v docker >/dev/null 2>&1; then
  apt-get install -y docker-compose-plugin
  docker info >/dev/null
  docker compose version
  exit 0
fi
[ ! -e /etc/apt/sources.list.d/docker.sources ] && [ ! -e /etc/apt/keyrings/docker.asc ] || exit 1
apt-get install -y ca-certificates curl
install -m 0755 -d /etc/apt/keyrings
curl --fail --silent --show-error --location "https://download.docker.com/linux/$ID/gpg" -o /etc/apt/keyrings/docker.asc
chmod a+r /etc/apt/keyrings/docker.asc
case "${VERSION_CODENAME:-}" in ''|*[!a-z0-9-]*) exit 1 ;; esac
printf 'Types: deb\nURIs: https://download.docker.com/linux/%s\nSuites: %s\nComponents: stable\nArchitectures: %s\nSigned-By: /etc/apt/keyrings/docker.asc\n' "$ID" "$VERSION_CODENAME" "$(dpkg --print-architecture)" > /etc/apt/sources.list.d/docker.sources
apt-get update
apt-get install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
docker info >/dev/null
docker compose version
`
		add("Installing Docker Engine and Compose", "Install Docker from its signed apt repository", guard+dockerSetup)
	}
	return steps
}

// Limit password authentication changes to root. Validate the full candidate
// configuration for this connection before changing the running SSH service.
// Existing Match rules or authentication policies are not silently overridden.
const rootSSHLoginScript = `config=/etc/ssh/sshd_config
[ -f "$config" ] && [ ! -L "$config" ]
command -v sshd >/dev/null
[ "$(passwd -S root | awk '{print $2}')" = P ]
set -- $SSH_CONNECTION
[ "$#" -eq 4 ]
connection="user=root,host=$1,addr=$1,laddr=$3,lport=$4"
candidate=$(mktemp /etc/ssh/.proxbottom-sshd.XXXXXX)
backup=$(mktemp /etc/ssh/.proxbottom-sshd-backup.XXXXXX)
trap 'rm -f "$candidate" "$backup"' EXIT
cp -p "$config" "$candidate"
cp -p "$config" "$backup"
if ! grep -Fxq '# ProxBottom: root password login' "$candidate"; then
  printf '\n# ProxBottom: root password login\nMatch User root\n    PermitRootLogin yes\n    PasswordAuthentication yes\n' >> "$candidate"
fi
sshd -t -f "$candidate"
effective=$(sshd -T -f "$candidate" -C "$connection")
printf '%s\n' "$effective" | grep -Fxq 'permitrootlogin yes'
printf '%s\n' "$effective" | grep -Fxq 'passwordauthentication yes'
printf '%s\n' "$effective" | grep -Eq '^authenticationmethods (any|password)$'
mv -f "$candidate" "$config"
if ! systemctl reload ssh; then
  mv -f "$backup" "$config"
  systemctl reload ssh || true
  exit 1
fi
`

// RemoveBootstrapKey removes only this setup's generated public key after the
// last SSH operation. User-provided authorized keys are left intact.
func RemoveBootstrapKey(ctx context.Context, h Host, auth ssh.AuthMethod, key ssh.PublicKey) error {
	if key == nil || key.Type() != ssh.KeyAlgoED25519 {
		return errors.New("invalid temporary key")
	}
	// Match the generated key's encoded blob, even if an SSH tool rewrote its comment.
	blob := strings.Fields(string(ssh.MarshalAuthorizedKey(key)))[1]
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client, cleanup, err := connect(ctx, h, auth)
	if err != nil {
		return err
	}
	defer cleanup()
	session, err := client.NewSession()
	if err != nil {
		return err
	}
	defer session.Close()
	return session.Run(`set -eu
[ "$(id -u)" = 0 ]
file=/root/.ssh/authorized_keys
[ -f "$file" ] && [ ! -L "$file" ]
tmp=$(mktemp /root/.ssh/.proxbottom-keys.XXXXXX)
trap 'rm -f "$tmp"' EXIT
awk -v blob='` + blob + `' '{ for (i=1;i<NF;i++) if ($i=="ssh-ed25519" && $(i+1)==blob) next; print }' "$file" > "$tmp"
chmod --reference="$file" "$tmp"
chown --reference="$file" "$tmp"
mv -f "$tmp" "$file"`)
}
