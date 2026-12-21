<p align="center">
  <img src="assets/branding/proxbottom-brand.png" alt="ProxBottom — A dependable bottom for your homelab." width="560">
</p>

# ProxBottom

**A dependable bottom for your homelab.**

An open-source, self-hosted, agentless Proxmox and Docker manager from SweenLab.

## Development preview

This preview implements the Docker management foundation: password-protected web access, SSH host enrollment (password or a generated per-host key), Compose discovery, explicit confirmation of the deployment context, manual pull/update, recurring opt-in updates and operation history. No per-host agent or Docker socket mount.

The Proxmox preview also supports independent HTTPS API-token connections, LXC inventory and confirmed start, graceful shutdown and restart. Link an enrolled Docker SSH connection to an LXC and open its Compose stacks from the Proxmox view. LXC package updates, backup management, creation/provisioning, new stack/file creation, and native companion apps are **planned, not implemented yet**. Proxmox operations have been tested with a simulated HTTPS API, not yet a live PVE node. Do not use this preview for unattended production updates. Test with a disposable Compose stack first.

## Setup

Requires Docker and Docker Compose. No management agents are needed on the remote hosts. There are two installation options: run the published container image (recommended), or build from source.

### Option A — Docker Compose only (no Git or source checkout)

The preview image is published as a [public GitHub container package](https://github.com/users/SweenLab/packages/container/package/proxbottom). The first external deployment is being validated; this is not a stable production release.

Create a directory for ProxBottom, for example `/opt/proxbottom`, and save the contents below as `docker-compose.yml`. You can also copy [compose.preview.yaml](compose.preview.yaml) directly.

```yaml
name: proxbottom

services:
  proxbottom:
    image: ghcr.io/sweenlab/proxbottom:preview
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

For isolated testing only, set `PROXBOTTOM_ALLOW_SHORT_PASSWORD=true` in `.env` to allow a six-character minimum. Keep the default `false` for normal use. To generate a strong random password instead, run `openssl rand -hex 16` locally and copy the result into `.env` (never share it or commit the file).

```bash
chmod 600 .env
```

```bash
docker compose up -d
```

To update this preview in the future:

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

Choose a unique admin password of at least 12 characters. Set the timezone as needed. Docker Compose reads the .env file; do not commit it.

```bash
docker compose up --build -d
```

### Access the web UI

Both installation options use the same service, named volume and port `8008` inside and outside the container. On a trusted private LAN, open `http://<host-ip>:8008`. Tailscale is optional. The default Compose mapping publishes to all host interfaces; keep it on a trusted network, never forward the port to the public internet, and use HTTPS through a private reverse proxy (or Tailscale Serve) for routine access. To restrict access to a proxy running locally on the Docker host, change the mapping to `127.0.0.1:8008:8008`. Short-password testing should be isolated from other users and devices.

Existing preview installs: before pulling a newer image that listens on 8008, replace any older mapping ending in `:8080` with `8008:8008` (or the loopback-only equivalent). Remove `PROXBOTTOM_PORT` from `.env`, since the port is configured directly in Compose. Leave the data volume unchanged.

The CI pipeline is configured to publish `ghcr.io/sweenlab/proxbottom:preview` after the isolated smoke tests pass. The preview tag tracks main; it is not a stable release.

## First use

1. Sign in with the admin password.
2. Add an SSH-accessible Docker host. Independently verify its SSH host-key fingerprint before accepting it. Use password or generated key authentication; for key authentication, authorize the displayed public key on the target.
3. Select the host and let ProxBottom discover its running and stopped containers and Compose stacks.
4. Confirm the exact working directory, ordered Compose files, custom environment files and profiles. Inspect the original deployment context; labels do not capture every invocation option or shell variable.

   **Edit files** is available as soon as a consistent Compose path is discovered, or after manual registration if discovery cannot infer it. Open a Compose file, its known environment files, the directory's existing `.env`, or an existing project-relative configuration file. It supports UTF-8 text up to 256 KiB on Linux hosts with GNU coreutils (standard on Debian/Ubuntu), not symbolic/hard links or general filesystem browsing. Save writes a private on-host backup (the displayed `.proxbottom-backup.*` path) and atomically replaces the file while preserving ownership and permissions. Changes made externally since loading cause a conflict instead of overwriting. Disable automatic update schedules on that host before saving and wait for active updates to finish; re-enable schedules deliberately afterwards. File contents are not persisted by ProxBottom. Use HTTPS or a trusted private connection when editing secrets. Save does not deploy or validate the full Compose project; use **Update stack** separately to validate and apply. A bind-mounted config file may still be observed by a running application. Keep backups private and remove them manually when no longer needed; backups may contain secrets.

5. Use **Update** to validate and pull images, then apply the Compose configuration and wait for services. This may restart or start services in the stack. Expand a row in **Activity** with its chevron to follow the connection, validation, pull and apply stages and see the elapsed time and outcome. Progress refreshes every three seconds and the stage history is retained after completion. Commands are shown without project-specific flags; raw remote output is not captured, to avoid recording secrets. Older activity records retain their original summary after the automatic database migration, but have no stage history. Verify health afterwards.
6. Enable a schedule per stack only after testing it. Schedules are off by default. Choose **Daily** (one or more times), **Weekly** (one weekday and time), or **Specific days** (one or more weekdays and times). No cron expression is needed. The server uses its configured `TZ` when you save the schedule; the next update is displayed in that timezone. The first run is the next matching calendar time. Nonexistent daylight-saving times are skipped; repeated wall-clock times run only at their first occurrence. After downtime, at most one overdue update is queued, and a scheduled occurrence is skipped if the stack already has a queued or running update. Existing hourly schedules retain their timing until deliberately replaced or disabled.

Use **Remove host** in the Docker view to disconnect and remove the host’s saved credentials, configuration, schedules, completed activity and LXC link. Wait until its queued or running updates finish first. No remote data or containers are removed, and the host can be added again. Remove any generated SSH public key on the target separately if it should no longer be authorized.

No update removes volumes or runs Compose down, prune or remove-orphans. Failed apply operations may leave partial changes. Do not assume that every image update is backwards compatible. Keep backups and review release notes. Interrupted operations require inspection before retrying.

## Proxmox preview

Use the **Proxmox** tab to add each independent server. Proxmox onboarding and power controls use only the Proxmox HTTPS API; SSH is not required for adding the Proxmox server.

- **Automatic setup (recommended):** enter the host and independently verify its TLS certificate fingerprint. Supply a one-time administrative Proxmox login (including realm, e.g. `root@pam`), and approve creation of a dedicated passwordless service user, privilege-separated token and uniquely named roles. ProxBottom stores only the encrypted token secret, never the administrative password or login ticket. Permissions allow reading node and guest inventory and controlling power at the IDs of LXCs discovered during onboarding. New LXCs will be visible, but an administrator must grant power permissions on their IDs separately. The grants are tied to guest IDs, so review them when reusing IDs. If your account requires two-factor authentication, use manual setup.
- **Manual API token:** create a dedicated token in Proxmox and enter its complete ID and secret. Grant `Sys.Audit` at `/nodes`, `VM.Audit` at `/vms`, and `VM.Audit, VM.PowerMgmt` at each explicitly approved LXC ID. For privilege-separated tokens, both the user and token need the relevant privileges.

Use HTTPS to reach ProxBottom, especially when entering an administrative login; HTTP does not encrypt browser-to-ProxBottom credentials. The Proxmox API connection pins the full SHA256 leaf certificate fingerprint; verify it against a trusted Proxmox source before accepting it. If that certificate is renewed, remove and re-enroll with its newly verified fingerprint. Removing a Proxmox connection clears its local token and LXC links, but preserves independently managed Docker connections as standalone hosts. It does not revoke the remote token or delete roles/users; the removal dialog shows the token ID so you can revoke it in Proxmox Permissions if no longer needed. Automatic setup attempts to remove newly created resources if enrollment fails and reports their names if cleanup needs review.

Start, shutdown, and restart are confirmed actions, and the UI polls the returned Proxmox task status. There is no forced shutdown, host reboot, deletion, or advanced configuration. Proxmox itself retains the full task history; the preview displays the most recent task in the current view. Avoid overlapping LXC power operations and Compose updates, including scheduled updates.

The **Docker** sidebar automatically imports the visible LXCs whenever you open or refresh the Docker tab. LXCs are grouped by their Proxmox connection, and standalone Docker hosts remain available. Pick an unconnected LXC to connect Docker directly (with live IP suggestions from the Proxmox API when available) or link an existing Docker host. Successful setup saves the association; no Proxmox SSH, guest agents, or guessed credentials are used. A Docker SSH connection is still required for Compose management. Guest discovery alone does not verify that Docker is installed. The **Proxmox** tab retains LXC power controls and the explicit Docker-link dropdown.

For optional **bulk Docker onboarding**, choose **Set up Docker connections after discovery** when adding a Proxmox server, or use **Connect LXCs** in the Docker sidebar. Select running guests that share an SSH username, port and password, and review their individual addresses and independently verify their SSH host-key fingerprints. LAN and Tailscale address preferences are optional; choose a different address per guest when needed. Only verified selections are attempted, once each; credentials and LXC links are saved only after successful Docker inspection. Guests that are stopped, unreachable, lack Docker access, or have different credentials can be skipped and configured separately. Individual password or generated-key enrollment remains available. Bulk connection does not install anything, restart containers, or enable update schedules.

## Security and persistence

The application runs as an unprivileged user and persists SQLite and encrypted SSH credentials in the named proxbottom-data volume. SSH connections pin the verified host key. AES-256-GCM protects stored credentials, but anyone controlling the process or the full data volume can decrypt them. Secure the volume and backups. Treat any Docker-capable SSH account as highly privileged.

Development preview credentials and database names from the previous DockBottom scaffold are not automatically migrated to the renamed Compose volume. Preserve the old volume if needed. No production migration has been performed.

## Roadmap

- Refine the integrated host → LXC → Compose → container layout and simplify linked SSH onboarding.
- LXC OS updates, backup trigger and backup scheduling.
- Creation wizard, incorporating [SweenLab LXC Creator](https://github.com/SweenLab/lxc-creator) where appropriate, installing user-selected tools, creating new Compose, env and configuration files, and stack controls.
- Preserve Proxmox as the interface for advanced hardware, network and destructive changes.
- Optional scoped integrations and companion apps later.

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
