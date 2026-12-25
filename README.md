<p align="center">
  <img src="assets/branding/proxbottom-brand.png" alt="ProxBottom — A dependable bottom for your homelab." width="560">
</p>

# ProxBottom

**A dependable bottom for your homelab.**

An open-source, self-hosted, agentless Proxmox and Docker manager from SweenLab.

## Features

- Dashboard: default landing page with Proxmox inventory, registered Docker connections, upcoming updates and recent activity. Navigate directly to a host from the overview.
- Docker: agentless SSH enrollment, Compose discovery, files and new stacks, lifecycle actions, manual and scheduled updates, expandable activity, searchable container inventory, published ports, on-demand CPU/RAM and logs.
- Proxmox: automatic or manual API-token setup, LXC discovery, start, graceful shutdown, restart, creation from downloaded templates, confirmed LXC deletion with automatic Docker cleanup, backup now and native recurring backups.
- Guest maintenance: Debian/Ubuntu package updates and selected tools including Docker Engine and Compose and optional Tailscale, over verified guest SSH. No SSH into Proxmox nodes.
- Independent hosts, optional bulk Docker onboarding, and safe removal of saved connections.

The application provides real operations, not simulated UI controls. Test on disposable guests and stacks first: automated tests use isolated Docker and simulated Proxmox endpoints, and not every operation has been validated on a real Proxmox server.

## Setup

Requires Docker and Docker Compose. No management agents are needed on the remote hosts. There are two installation options: run the published container image (recommended), or build from source.

### Option A — Docker Compose only (no Git or source checkout)

The container image is published as a [public GitHub container package](https://github.com/users/SweenLab/packages/container/package/proxbottom). The latest tag tracks tested builds from main. To pin a version, use an image tag from [GitHub Releases](https://github.com/SweenLab/proxbottom/releases), such as `ghcr.io/sweenlab/proxbottom:1.5.0`.

Create a directory for ProxBottom, for example `/opt/proxbottom`, and save the contents below as `docker-compose.yml`. You can also copy [compose.image.yaml](compose.image.yaml) directly.

```yaml
name: proxbottom

services:
  proxbottom:
    image: ghcr.io/sweenlab/proxbottom:latest
    container_name: proxbottom
    restart: unless-stopped
    ports:
      - "8008:8008"
    environment:
      TZ: ${TZ:-UTC}
      PROXBOTTOM_ADMIN_PASSWORD: ${PROXBOTTOM_ADMIN_PASSWORD:-}
      PROXBOTTOM_ALLOW_SHORT_PASSWORD: ${PROXBOTTOM_ALLOW_SHORT_PASSWORD:-false}
    volumes:
      - proxbottom-data:/data
    read_only: true
    tmpfs:
      - /tmp
    cap_drop:
      - ALL
    security_opt:
      - no-new-privileges:true

volumes:
  proxbottom-data:
```

In the same directory, create a file named `.env`:

```dotenv
# Set a unique admin password (minimum 12 characters).
PROXBOTTOM_ADMIN_PASSWORD=
PROXBOTTOM_ALLOW_SHORT_PASSWORD=false
TZ=America/New_York
```

Fill in your password privately. Use single quotes around the password if it contains a dollar sign. Restrict file permissions and start the service:

For isolated testing only, set `PROXBOTTOM_ALLOW_SHORT_PASSWORD=true` in `.env` to allow a six-character minimum. Keep the default `false` for normal use. To generate a strong random password instead, generate one locally and copy the result into `.env` (never share it or commit the file).

```bash
openssl rand -hex 32
```

```bash
chmod 600 .env
```

```bash
docker compose up -d
```

To update ProxBottom:

```bash
docker compose pull
```

```bash
docker compose up -d
```

### Option B — Build from source

On a dedicated test host:

```bash
git clone https://github.com/SweenLab/proxbottom.git
cd proxbottom
```

Copy the example configuration:

```bash
cp .env.example .env
chmod 600 .env
nano .env
```

Choose a unique admin password of at least 12 characters. To generate a strong random password, run:

```bash
openssl rand -hex 32
```

Copy the result into `.env` privately. Set the timezone as needed. Docker Compose reads the .env file; do not commit it.

```bash
docker compose up --build -d
```

### Access the web UI

Both installation options use the same service, named volume and port `8008` inside and outside the container. On a trusted private LAN, open `http://<host-ip>:8008`. Tailscale is optional. The default Compose mapping publishes to all host interfaces; keep it on a trusted network, never forward the port to the public internet, and use HTTPS through a private reverse proxy (or Tailscale Serve) for routine access. To restrict access to a proxy running locally on the Docker host, change the mapping to `127.0.0.1:8008:8008`. Short-password testing should be isolated from other users and devices.

Existing installs: before pulling a newer image that listens on 8008, replace any older mapping ending in `:8080` with `8008:8008` (or the loopback-only equivalent). Remove `PROXBOTTOM_PORT` from `.env`, since the port is configured directly in Compose. Leave the data volume unchanged.

The CI pipeline is configured to publish `ghcr.io/sweenlab/proxbottom:latest` after the isolated smoke tests pass. The legacy preview tag remains an alias for existing installations.

## First use

1. Sign in with the admin password.
2. Add an SSH-accessible Docker host. Independently verify its SSH host-key fingerprint before accepting it. Use password or generated key authentication; for key authentication, authorize the displayed public key on the target.
3. Select the host and let ProxBottom discover its running and stopped containers and Compose stacks.
4. Confirm the exact working directory, ordered Compose files, custom environment files and profiles. Inspect the original deployment context; labels do not capture every invocation option or shell variable.

   **Edit files** is available as soon as a consistent Compose path is discovered, or after manual registration if discovery cannot infer it. Open a Compose file, its known environment files, the directory's existing `.env`, or an existing project-relative configuration file. It supports UTF-8 text up to 256 KiB on Linux hosts with GNU coreutils (standard on Debian/Ubuntu), not symbolic/hard links or general filesystem browsing. Save writes a private on-host backup (the displayed `.proxbottom-backup.*` path) and atomically replaces the file while preserving ownership and permissions. Changes made externally since loading cause a conflict instead of overwriting. Disable automatic update schedules on that host before saving and wait for active updates to finish; re-enable schedules deliberately afterwards. File contents are not persisted by ProxBottom. Use HTTPS or a trusted private connection when editing secrets. Save does not deploy or validate the full Compose project; use **Update stack** separately to pull images and apply. A bind-mounted config file may still be observed by a running application. Keep backups private and remove them manually when no longer needed; backups may contain secrets.

5. Use **Update** (manual or scheduled) to run `docker compose pull` followed by `docker compose up -d` in the confirmed project context. A failed pull stops before applying changes. This may restart or start services in the stack. Compose handles configuration validation itself. Expand a row in **Activity** with its chevron to follow the connection, pull and apply stages and see the elapsed time and outcome. Progress refreshes every three seconds and the stage history is retained after completion. Commands are shown without project-specific flags. On failure, ProxBottom reports recognized diagnostic categories and the exit code; bounded command output is classified in memory and never saved or displayed, to avoid leaking secrets. Unclassified failures require running the failed command on the target to see its exact output. Older activity records retain their original summary after the automatic database migration, but have no stage history. Verify health afterwards.
6. Enable a schedule per stack only after testing it. Schedules are off by default. Choose **Daily** (one or more times), **Weekly** (one weekday and time), or **Specific days** (one or more weekdays and times). No cron expression is needed. The server uses its configured `TZ` when you save the schedule; the next update is displayed in that timezone. The first run is the next matching calendar time. Nonexistent daylight-saving times are skipped; repeated wall-clock times run only at their first occurrence. After downtime, at most one overdue update is queued, and a scheduled occurrence is skipped if the stack already has a queued or running update. Existing hourly schedules retain their timing until deliberately replaced or disabled.

Use **Remove host** in the Docker view to disconnect and remove the host’s saved credentials, configuration, schedules, completed activity and LXC link. Wait until its queued or running updates finish first. No remote data or containers are removed, and the host can be added again. Remove any generated SSH public key on the target separately if it should no longer be authorized.

The Update stack action never removes volumes or runs Compose down, prune or remove-orphans. Failed apply operations may leave partial changes. Do not assume that every image update is backwards compatible. Keep backups and review release notes. Interrupted operations require inspection before retrying.

## Proxmox management

Use the **Proxmox** tab to add each independent server. Proxmox onboarding and power controls use only the Proxmox HTTPS API; SSH is not required for adding the Proxmox server.

- **Automatic setup (recommended):** enter the host and independently verify its TLS certificate fingerprint. Supply a one-time administrative Proxmox login (including realm, e.g. `root@pam`), and approve creation of a dedicated passwordless service user, privilege-separated token and uniquely named roles. ProxBottom stores only the encrypted token secret, never the administrative password or login ticket. Permissions allow reading node and guest inventory and controlling power at the IDs of LXCs discovered during onboarding. New LXCs created in ProxBottom can receive the scoped power grant after creation; other newly discovered guests need a grant separately. The grants are tied to guest IDs, so review them when reusing IDs. If your account requires two-factor authentication, use manual setup.
- **Manual API token:** create a dedicated token in Proxmox and enter its complete ID and secret. Grant `Sys.Audit` at `/nodes`, `VM.Audit` at `/vms`, and `VM.Audit, VM.PowerMgmt` at each explicitly approved LXC ID. For privilege-separated tokens, both the user and token need the relevant privileges.

Use HTTPS to reach ProxBottom, especially when entering an administrative login; HTTP does not encrypt browser-to-ProxBottom credentials. The Proxmox API connection pins the full SHA256 leaf certificate fingerprint; verify it against a trusted Proxmox source before accepting it. If that certificate is renewed, remove and re-enroll with its newly verified fingerprint. Removing a Proxmox connection clears its local token and LXC links, but preserves independently managed Docker connections as standalone hosts. It does not revoke the remote token or delete roles/users; the removal dialog shows the token ID so you can revoke it in Proxmox Permissions if no longer needed. Automatic setup attempts to remove newly created resources if enrollment fails and reports their names if cleanup needs review.

Start, shutdown, and restart are confirmed actions, and the UI polls the returned Proxmox task status. There is no forced shutdown, host reboot, or advanced configuration. Proxmox itself retains the full task history; the app displays the most recent task in the current view. Avoid overlapping LXC power operations and Compose updates, including scheduled updates.

The **Docker** sidebar automatically imports the visible LXCs whenever you open or refresh the Docker tab. LXCs are grouped by their Proxmox connection, and standalone Docker hosts remain available. Pick an unconnected LXC to connect Docker directly (with live IP suggestions from the Proxmox API when available) or link an existing Docker host. Successful setup saves the association; no Proxmox SSH, guest agents, or guessed credentials are used. A Docker SSH connection is still required for Compose management. Guest discovery alone does not verify that Docker is installed. The **Proxmox** tab retains LXC power controls and the explicit Docker-link dropdown.

For optional **bulk Docker onboarding**, choose **Set up Docker connections after discovery** when adding a Proxmox server, or use **Connect LXCs** in the Docker sidebar. Select running guests, choose the SSH username and port independently for each one, and review their individual addresses and independently verify their SSH host-key fingerprints. Enter a separate password for each verified guest (default), or choose the shared-password option if all verified guests use the same password. Neither a shared password nor a shared SSH user is required. LAN and Tailscale address preferences are optional; choose a different address per guest when needed. Only verified selections are attempted, once each; credentials and LXC links are saved only after successful Docker inspection. Guests that are stopped, unreachable, or lack Docker access can be skipped and configured separately. Individual password or generated-key enrollment remains available. Bulk connection does not install anything, restart containers, or enable update schedules.

## Security and persistence

The application runs as an unprivileged user and persists SQLite and encrypted SSH credentials in the named proxbottom-data volume. SSH connections pin the verified host key. AES-256-GCM protects stored credentials, but anyone controlling the process or the full data volume can decrypt them. Secure the volume and backups. Treat any Docker-capable SSH account as highly privileged.

Development preview credentials and database names from the previous DockBottom scaffold are not automatically migrated to the renamed Compose volume. Preserve the old volume if needed. No production migration has been performed.

## LXC deletion

Shut down the guest, then select **Delete** on its Proxmox LXC row. Verify the node, hostname and VMID, and type its exact VMID to confirm. Use a saved API token with the required deletion privileges or a temporary Proxmox login (the automatically provisioned token has only inventory and power permissions). If a Docker connection is linked to the guest, ProxBottom pauses its scheduled and manual updates while deletion runs, then automatically removes its saved connection, credentials, schedules, stack configuration and activity after Proxmox confirms success. If the deletion task fails, the connection is retained. Wait for any already queued or running Docker operations to finish before deleting. ProxBottom checks that the named LXC is still stopped before sending the deletion request to Proxmox. It never forces deletion, bypasses locks, purges unrelated configuration or deletes unreferenced disks. Proxmox removes the guest and its owned storage; existing backup archives remain. Review backup jobs and other remaining references before reusing the VMID. The latest task displays Proxmox's completion status and refreshes the inventory.

## LXC creation and backups

Select **Create LXC** on a connected Proxmox node. Load the node's downloaded templates, storage and network bridges. Choose the guest ID, hostname, resources, network (including optional MTU), root credentials and nesting. The stored API token may be used if it has enough privileges; otherwise enter a one-time administrative login. For automatically enrolled hosts, opt in to a power permission grant after successful guest creation. If the grant fails or the app restarts before it finishes, grant the corresponding scoped role manually in Proxmox.

**Allow root SSH password login** is optional and off by default. Select it to enable password authentication for root in the new guest using the root password entered in the wizard; a password is required and the guest starts after creation. It requires the same verified guest SSH setup as tool installation. ProxBottom validates the new OpenSSH configuration before reloading SSH, preserves the existing authentication policy for other users, and reports failure if the requested configuration cannot be applied. Use a strong password and a trusted private network.

Choose optional **Tools to install** in the creation wizard: Docker Engine and Compose, Tailscale, and common Debian/Ubuntu tools. Selecting tools starts the guest after creation; Docker or Tailscale enables nesting. Selecting Tailscale automatically passes through `/dev/net/tun` using Proxmox device passthrough (Proxmox VE 8.1+; the creating account needs the device configuration permission, normally `root@pam`). Choose Tailscale SSH and whether to accept Tailscale DNS independently. Tailscale is installed from its signed apt repository and the preferences are set; sign in to your tailnet separately.

Choose a Debian/Ubuntu template with a running SSH server and root public-key access. After creation, the wizard reports the guest's discovered addresses. Independently verify its SSH fingerprint once; then ProxBottom completes the requested guest setup using a temporary, automatically injected SSH key. Your own root password / SSH public key is preserved. The temporary private key and API session are not persisted; the public key is removed after installation when SSH is available. Keep the wizard open during setup. If setup is skipped, the temporary private key is discarded immediately; if interrupted, it expires within one hour or when the service restarts; remove the uniquely marked `proxbottom-bootstrap-…` public key from the guest's authorized keys if it remains. No automatic enrollment into Docker or a tailnet occurs. If the template lacks SSH access, configure it independently and use maintenance after connecting.

The setup dialog shows a live checklist of creation, SSH verification, individual selected tool installs, optional root SSH configuration, and temporary key cleanup. Completed steps receive checkmarks; errors identify the failed stage and subsequent unattempted steps remain marked as not run. The progress counts completed stages, not download percentage or estimated time.

The new guest appears after inventory refresh. Connect its SSH login under Docker to manage Compose. Use **Maintenance** to install additional tools or upgrade Debian/Ubuntu packages. For an already-existing guest, TUN access must be configured in Proxmox before setting Tailscale preferences. No Proxmox host shell or agent is used; template download and advanced host/guest settings stay in Proxmox.

Create a stack in a new directory from **Create stack**, then create additional text configuration files in **Edit files**. The parent directory must exist; existing paths are never overwritten. Review the configuration and select **Up** to deploy. **Actions** supports up, down, start, stop and restart. Down removes the stack's containers and networks, not named volumes; anonymous volumes may not be reattached. Disable automatic updates before stopping a stack or performing guest maintenance.

Choose **Backups** for a guest. Select storage and snapshot, suspend or stop mode. Run a backup immediately or create a daily, weekly or specific-day native Proxmox backup schedule (server timezone). Each schedule has one time; add multiple schedules for multiple times. Remove only schedules created by ProxBottom for that LXC. Existing backup files and other native jobs are never removed. Native schedules keep running without ProxBottom; remove them before disconnecting if you do not want them to continue. Manual backup requires VM.Backup and storage allocation permissions; native schedules require Proxmox Sys.Modify. A one-time administrative login can be used for these actions.

Advanced configuration, forced stops and destructive guest operations remain in Proxmox. Native companion apps and optional integrations remain future work.

## Development

Go 1.26+, Node.js 24+, npm. From the repository root:

```bash
cd web
npm ci
npm run build
cd ..
go test ./...
go vet ./...
```

Set PROXBOTTOM_ADMIN_PASSWORD for local development (or PROXBOTTOM_ADMIN_PASSWORD_FILE), then run:

```bash
go run ./cmd/proxbottom
```

The server uses local-only access and ignored data/ by default. PROXBOTTOM_ADDR, PROXBOTTOM_DATA_DIR and PROXBOTTOM_WEB_DIR can override defaults. The CLI remains available via proxbottom host --help.

The CI workflow exercises real Compose discovery and updates against an isolated Docker engine, builds the single-container deployment, checks startup and persistent volume behavior.

## Branding

The peach logo, thin typography, charcoal and sunset colors celebrate lesbian pride. See [branding](assets/branding/README.md) for the approved PROX-07 artwork.

## License

[MIT](LICENSE)
