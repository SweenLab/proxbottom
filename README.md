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

Development foundation only. The Go HTTP service initializes SQLite, reports readiness via `/api/health`, and serves a React/TypeScript startup view using Tailwind CSS and the approved branding. No managed host onboarding, credentials, container actions, scheduling or authentication exist yet. **Not for production management.** There is no published Docker image yet.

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

The service binds to loopback by default. Do not publish it or use a public tunnel at this development stage. The single runtime container runs as an unprivileged user and persists SQLite in the named `dockbottom-data` volume. No Docker socket is mounted, no management agents are needed, and no remote actions are available.

Stop it without deleting persistent data:

```bash
docker compose down
```

Optional environment variables for Compose: `DOCKBOTTOM_PORT` (default 8080) and `TZ` (default UTC). The internal port remains 8080.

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

The Docker build runs the Go tests and frontend typecheck/build. Foundation CI builds and starts the Compose service, checks its API and frontend, verifies non-root runtime and restarts it with its data volume retained.

## Structure

- `cmd/dockbottom/`: application entry point and graceful shutdown.
- `internal/database/`: SQLite initialization, migrations and readiness checks.
- `internal/server/`: HTTP routes and static serving.
- `web/`: Vite, React, TypeScript and Tailwind.
- `assets/branding/`: canonical logo, favicon and visual identity.
- `compose.yaml` and `Dockerfile`: single-container deployment.

## Branding

The peach logo, thin typography, charcoal and sunset colors celebrate lesbian pride. See [the branding reference](assets/branding/README.md).

## License

[MIT](LICENSE)
