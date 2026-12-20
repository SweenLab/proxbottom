<p align="center">
  <img src="assets/branding/dockbottom-brand.png" alt="DockBottom — A dependable bottom for your stacks." width="560">
</p>

# DockBottom

**A dependable bottom for your stacks.**

DockBottom is an early-stage, open-source project for simple, self-hosted, agentless Docker Compose management.

## Project goals

- Connect to existing Docker hosts over SSH without deploying management agents.
- Discover existing Compose projects, with a manual path fallback.
- Provide one uncomplicated dashboard for container and stack status.
- Run deliberate manual and opt-in scheduled Compose pulls and updates using the original project configuration.
- Keep credentials protected and log update operations; never require a publicly exposed Docker socket.

## Current status

Early development. The Go HTTP service initializes SQLite, reports readiness via `/api/health`, and serves a React/TypeScript startup view. Local operator-only SSH enrollment and read-only Compose discovery are available through the CLI. The browser UI cannot access enrolled hosts or credentials yet. Container actions, scheduling, and web authentication are not implemented. **Not for production management.** There is no published Docker image yet.

## Run the development foundation with Docker Compose

Clone the repository on a Docker-enabled development machine.

```bash
git clone https://github.com/SweenLab/dockbottom.git
cd dockbottom
docker compose up --build -d
```

Open http://127.0.0.1:8080 on that machine. Verify the service:

```bash
docker compose ps
curl -fsS http://127.0.0.1:8080/api/health
```

Expected readiness response:

```json
{"status":"ready","database":"ready"}
```

The service binds to loopback by default. Do not publish it or use a public tunnel at this development stage. The single runtime container runs as an unprivileged user and persists SQLite in the named `dockbottom-data` volume. No Docker socket is mounted, no management agents are needed, and no remote write actions are available.

Stop it without deleting persistent data:

```bash
docker compose down
```

Optional environment variables for Compose: `DOCKBOTTOM_PORT` (default 8080) and `TZ` (default UTC). The internal port remains 8080.

## Read-only discovery (development CLI)

Host enrollment supports **either SSH password or a generated per-host Ed25519 key**.
Verify the remote SSH server fingerprint independently (from its trusted console, not an unverified network scan). The client requires a matching SHA256 fingerprint of the negotiated host key before authenticating. The remote SSH account must already be able to run Docker inspection commands; Docker access is highly privileged. Do not grant new access to production hosts just to test this preview.

See the CLI help:

```bash
docker compose exec dockbottom /app/dockbottom host --help
```

For key authentication, use `host add` with `--auth key` (default), and authorize the printed public key on the intended account only after approval. For password authentication, use `--auth password`; the CLI prompts without echoing the password. Never pass a password as a command-line argument. Enrollment stores connection metadata and encrypted credential files; it makes no remote connection.

For an enrolled host named `test-host`:

```bash
docker compose exec dockbottom /app/dockbottom host discover --name test-host
```

Discovery uses `docker ps -a` and a restricted `docker inspect` template. It includes stopped containers, grouped by Compose project, with standalone containers listed separately. Compose working directory, ordered config files, and environment-file paths are inferred from labels when present and consistent. It never reads Compose file contents, environment variables, or .env files, and never runs a mutation command.

If labels are missing or inconsistent, a local operator can register the actual paths with `host set-compose`. Repeat `--file` and `--env-file` in their original order. Use `--env-context-known` only after confirming the complete environment-file context (including whether there are no custom files). The override does not edit or verify remote files. Paths inferred from labels can be ambiguous (for example, comma-containing paths), and metadata does not capture all Compose invocation options, shell variables or profile settings. Verify actual invocation context before implementing any updates.

### Credential protection

The app encrypts saved passwords and private keys with authenticated AES-256-GCM. Credentials and a generated master key live in restricted files under `/data/ssh`, separate from SQLite. This protects the database itself from containing secrets, but **anyone with access to the full data volume or control of the DockBottom process can decrypt the credentials**. Treat the complete volume and any backups as sensitive; retain the master key with your backups and do not commit them to Git. No HTTP endpoint exposes these credentials. A web management interface will require authentication and further security review before deployment.

## Local development

Requirements: Go 1.26+, Node.js 24+, npm.

Build the frontend:

```bash
cd web
npm ci
npm run build
cd ..
```

Run the Go service from the repository root:

```bash
go run ./cmd/dockbottom
```

In a second terminal, for frontend hot reload:

```bash
cd web
npm run dev
```

Vite proxies API requests to the Go service on 127.0.0.1:8080. The server defaults to local-only access and stores the development database in the ignored `data/` directory. Override `DOCKBOTTOM_ADDR`, `DOCKBOTTOM_DATA_DIR` or `DOCKBOTTOM_WEB_DIR` for development as needed.

## Checks

```bash
go test ./...
go vet ./...
cd web
npm ci
npm run build
```

The Docker build runs the Go tests and frontend typecheck/build. The SSH tests cover key/password authentication, fingerprint rejection, credential persistence and conflicting Compose paths. CI also exercises discovery against actual Compose-created containers on an isolated runner. Foundation CI builds and starts the Compose service, checks its API and frontend, verifies non-root runtime and restarts it with its data volume retained.

## Structure

- `cmd/dockbottom/`: application entry point and graceful shutdown.
- `internal/database/`: SQLite initialization, migrations and readiness checks.
- `internal/server/`: HTTP routes and static serving.
- `internal/hosts/`: encrypted credentials, SSH transport, and read-only Compose discovery.
- `web/`: Vite, React, TypeScript and Tailwind.
- `assets/branding/`: canonical logo, favicon and visual identity.
- `compose.yaml` and `Dockerfile`: single-container deployment.

## Branding

The peach logo, thin typography, charcoal and sunset colors celebrate lesbian pride. See [the branding reference](assets/branding/README.md).

## License

[MIT](LICENSE)
