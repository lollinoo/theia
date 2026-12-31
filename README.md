# Theia

![Theia monitoring app — topology, health, infrastructure, analytics, and operations](docs/assets/theia-presentation.png)

Theia is a network topology and operations platform for MikroTik and ISP-style environments. It combines a live topology canvas, SNMP-based discovery, runtime health, device and instance backups, role-based administration, and a local WinBox Bridge Connector into one workflow.

The project is currently built as a Docker-first Go and React application. For complete setup, production, staging, keyring, and API details, see [SETUP.md](SETUP.md).

## Vision

Theia aims to make network state visible and actionable without requiring operators to jump between spreadsheets, monitoring dashboards, terminal sessions, and vendor tools.

The long-term direction is an operations surface that can:

- discover devices and links from real network telemetry;
- visualize topology in maps and operational areas;
- keep runtime health, reachability, and interface state fresh in the browser;
- preserve device and instance backups for recovery;
- launch vendor tools such as WinBox from the topology with audited, per-user access;
- support teams through RBAC, audit trails, and safe credential handling.

## Current State

Theia currently includes:

- **Topology canvas**: interactive React Flow canvas with devices, links, saved maps, areas, ghost devices, visual colors, zoom controls, and runtime overlays.
- **Discovery and monitoring**: SNMP device polling, LLDP/CDP topology discovery, native VictoriaMetrics (`remote_write`) and VictoriaLogs storage, built-in UDP/TCP Syslog receiver (`5514/udp+tcp`), native ECharts dashboards with built-in presets and best-effort Grafana JSON import, Log Explorer with Live Tail SSE, native alerting engine (18 built-in presets), and realtime WebSocket updates. Optional external Prometheus/SNMP exporter/Grafana remain supported.
- **Device operations**: device CRUD, SNMP profiles, credential profiles, WinBox credential assignment, probe ports, notes, tags, and vendor-aware behavior.
- **Backups**: SSH/SFTP device backups, bulk backup runs with pause/resume/cancel support, backup file downloads, PostgreSQL instance backup and restore flows, and backup retention settings.
- **Administration**: first-party password auth, session and CSRF protection, RBAC permissions, admin users, roles, role permissions, password reset, and audit logs.
- **Bridge Connector**: local desktop connector for launching WinBox from Theia with per-user Bridge Secrets and one-time launch tokens.
- **WISP lab**: Docker-based MikroTik-flavoured lab topology with FRRouting, OSPF, BGP/default-route checks, SNMP/LLDP data, and seed scripts for repeatable demos.
- **Deployment surfaces**: guided Docker and Kubernetes administration, encrypted verified recovery, and Linux AMD64/ARM64 release bundles; existing Compose stacks and Makefile targets remain available for development.

## Architecture

Theia is organized around a Go backend, PostgreSQL persistence, bundled VictoriaMetrics and VictoriaLogs monitoring stores, a React/Vite frontend, and optional external integrations.

```text
Browser
  |
  | REST + SSE + WebSocket
  v
React/Vite frontend  <---- Caddy HTTPS proxy in managed deployments
  |
  v
Go backend API
  |-- PostgreSQL repositories and migrations
  |-- SNMP discovery and polling workers
  |-- native remote_write metrics, Syslog (5514/udp+tcp), and LogsQL proxy
  |-- native dashboards, alerting engine, and WebSocket runtime hub
  |-- backup schedulers and Instance Restore services
  |-- auth, RBAC, audit, settings, and bridge services
  |
  +--> Network devices via SNMP / SSH / SFTP (and inbound Syslog 5514/udp+tcp)
  +--> VictoriaMetrics (:8428) & VictoriaLogs (:9428)
  +--> Optional Prometheus / SNMP exporter (--profile metrics)
  +--> local WinBox Bridge Connector
```

### Backend

The backend entrypoint is `cmd/theia`. It loads configuration, wires repositories and services, starts polling, metrics `remote_write`, Syslog ingestion, alert evaluation, and backup workers, exposes `/api/v1` REST and SSE endpoints, serves `/api/v1/ws` for realtime browser updates, and exposes `/metrics` for Prometheus-compatible scraping. Managed deployments verify offline PostgreSQL migrations before HTTP startup through the shared maintenance engine.

The main backend packages live under `internal/`:

- `internal/api`: HTTP routing, handlers, middleware, auth and route policy boundaries.
- `internal/service`: domain orchestration for devices, backups, auth, bridge launch flow, settings, vendors, and instance restore.
- `internal/repository/postgres`: PostgreSQL repositories and migrations.
- `internal/snmp`, `internal/collector`, `internal/worker`: discovery, polling, runtime snapshots, and metric collection.
- `internal/metrics/remotewrite`, `internal/victorialogs`, `internal/syslog`: VictoriaMetrics `remote_write` batching/self-metrics push, VictoriaLogs JSONLine ingestion and LogsQL queries, and UDP/TCP Syslog parsing/rate limiting.
- `internal/monitoringquery`, `internal/monitoringdashboards`, `internal/monitoringalerts`: PromQL/LogsQL query proxy, native dashboard presets and Grafana JSON importer, and alert rule evaluation/notifications.
- `internal/ws`: WebSocket message contracts, runtime snapshots, deltas, resync behavior, and hub metrics.
- `internal/domain`: shared domain models and repository interfaces.

### Frontend

The frontend lives in `frontend/` and uses React, Vite, TypeScript, React Flow, D3 force layout helpers, ECharts, Tailwind, Biome, Vitest, and Playwright.

The top-level app keeps the topology canvas mounted while switching between canvas, topology hub, monitoring, dashboard, admin, and user settings views. It uses REST endpoints for canonical topology, monitoring, and configuration data, SSE for Log Explorer Live Tail, and `/api/v1/ws` for realtime runtime state and alert events.

### Data Flow

1. Devices are created manually, through seed scripts, or from lab workflows.
2. The backend probes devices with SNMP and discovers interfaces, LLDP/CDP neighbors, vendor details, and runtime health.
3. Canonical devices, links, maps, positions, areas, credentials, backup records, monitoring dashboards/alert rules/datasources, users, roles, and settings are stored in PostgreSQL.
4. Workers push polled device/interface/self metrics to VictoriaMetrics via `remote_write`, ingest device Syslog (`5514/udp+tcp`) into VictoriaLogs, and evaluate alert rules against VictoriaMetrics/VictoriaLogs.
5. The WebSocket hub broadcasts full snapshots, deltas, topology changes, alert events, and resync notices to browser clients.
6. The frontend combines canonical topology with runtime state to render the live canvas, native monitoring workspace, dashboards, alerts, panels, and admin workflows.

## Installation

For server deployments, the standalone administration command automates secrets,
PostgreSQL initialization, migrations, HTTPS and first-administrator activation:

```sh
theia-admin install -dir /opt/theia -hostname theia.example.org
```

Use the administration binary from a versioned release. See
[instance administration](OPERATIONS.md) for LAN certificates, external PostgreSQL,
upgrade, backup and replacement-host restore. Docker hosts need Docker and Compose;
`install -platform kubernetes` uses an existing cluster, Helm and kubectl.

The fastest way to run Theia locally is the Docker Compose development stack. No local Go or Node.js install is required for the standard dev path.

Prerequisites:

- Docker 24+
- Docker Compose
- Make
- `curl`

Start the stack:

```bash
git clone https://github.com/lollinoo/theia.git
cd theia
make dev
```

Open http://localhost:3000 and sign in with:

- username: `administrator`
- password: `theia`

The first login requires a password change before normal API and UI workflows continue.

Common development URLs:

- Frontend: http://localhost:3000
- Backend API: http://localhost:8080
- PostgreSQL: `127.0.0.1:5432`
- VictoriaMetrics: http://localhost:8428
- VictoriaLogs: http://localhost:9428
- Syslog receiver: `5514/udp`, `5514/tcp`
- Optional legacy Prometheus (`--profile metrics`): http://localhost:9090
- Optional legacy SNMP exporter (`--profile metrics`): http://localhost:9116

For a self-contained topology demo:

```bash
make wisp-lab
make wisp-seed-all
```

Before seeding, export `THEIA_API_USERNAME=administrator` and `THEIA_API_PASSWORD` with your **current Theia login password** (the new password after the first-login change). See [WISP seed authentication](SETUP.md#wisp-seed-authentication) for Bash and PowerShell examples; the seed targets do not load these variables from `.env` automatically.

For the full setup guide, including production, staging, configuration, keyring rotation, API auth, troubleshooting, and WISP lab details, read [SETUP.md](SETUP.md).

> [!IMPORTANT]
> The Docker Compose stacks use PostgreSQL 18 and dedicated PostgreSQL 18 volumes. An existing PostgreSQL 17 deployment cannot be upgraded safely with only `docker compose pull` and `docker compose up`: migrate the database into the new volume first. Follow the [PostgreSQL 17 to 18 production migration procedure](SETUP.md#migrating-bundled-production-postgresql-17-to-18), which preserves the original PostgreSQL 17 volume for rollback.

## Grafana Dashboards

Theia includes built-in native Monitoring presets (**Network Fleet Overview**, **Device / MikroTik Operations**, **Device Logs**, and **Theia Metrics**) backed by VictoriaMetrics and VictoriaLogs, plus a best-effort native **Grafana JSON Importer** in the Monitoring workspace. The JSON files under [`grafana/mikrotik-metrics/`](grafana/mikrotik-metrics/) and [`grafana/theia-metrics/`](grafana/theia-metrics/) remain available for optional external Grafana/Loki setups or as reference templates for native import. Grafana and Loki are operator-managed external services; Theia's Compose stacks do not provision them.

| Dashboard | Datasource | Coverage |
| --- | --- | --- |
| [MikroTik Operations - Full](grafana/mikrotik-metrics/mikrotik-graphs.json) | Prometheus / VictoriaMetrics | Identity, hardware, uptime, CPU, RAM, environment, physical and PPPoE traffic, Ethernet state, link-down events, capacity, and FCS errors. |
| [MikroTik Logs - Full](grafana/mikrotik-metrics/mikrotik-logs.json) | Loki (native equivalent in Log Explorer) | Filtered and severity totals, topic trends, top topics, and detailed RouterOS log exploration. |

For external Grafana, use **Dashboards -> New -> Import** for each JSON file and map its datasource variable. Inside Theia, use **Monitoring -> Dashboards -> Import JSON** for best-effort native conversion.

## Bridge Connector

The Bridge Connector lets an authenticated user launch WinBox locally from Theia without exposing raw device passwords to the browser.

The high-level flow is:

1. A user generates a personal Bridge Secret in **User Settings -> Bridge Connector**.
2. The user downloads and starts the platform-specific `winbox-bridge` connector.
3. The local connector setup wizard stores the Theia URL, allowed browser origin, bridge port, WinBox path, and Bridge Secret.
4. When the user launches WinBox from Theia, the backend creates a short-lived one-time launch token for the selected device.
5. The browser sends that launch token to the local connector at `http://localhost:<bridge-port>/launch`.
6. The connector sends the launch token plus its Bridge Secret to Theia.
7. The backend validates the user, secret, token, expiry, token reuse, and WinBox credential assignment.
8. The connector receives the device IP, username, and password, then starts WinBox locally.

Bridge authentication is per-user. Connector binaries are served to authenticated users when `THEIA_BRIDGE_BINARIES_DIR` points to built files such as `winbox-bridge-linux-amd64` or `winbox-bridge-windows-amd64.exe`.

For the full connector setup, stable install paths, advanced `config.json` shape, LAN-origin notes, and migration guidance, see [User Settings and Bridge Connector](SETUP.md#user-settings-and-bridge-connector).

## Use Cases

- **ISP topology operations**: model core, POP, edge, tower, and subscriber network layers with maps, areas, link health, and routing lab fixtures.
- **Network discovery**: seed or add devices, run SNMP/LLDP/CDP discovery, and build a topology that reflects observed neighbor data.
- **Live monitoring**: track reachability, interface status, traffic counters, health states, native ECharts dashboards, Metrics Explorer, Log Explorer with Live Tail SSE, and built-in alerting in one browser session.
- **Operational maps**: create saved maps, materialize area views, preserve manual device placement, and use ghost devices to keep cross-area context visible.
- **Device access**: launch WinBox from a topology node through a local, audited, per-user bridge flow.
- **Backup and recovery**: schedule or run Device Backups, download backup files, run bulk operations, and create or restore encrypted Instance Backups (covering PostgreSQL including `monitoring_*` configuration/secrets, retained Device Backups, SSH known hosts, and certificates; raw VictoriaMetrics and VictoriaLogs volumes are excluded and managed separately).
- **Restore session safety**: a completed instance restore revokes every login session restored from the archive; all connected users and devices are returned to the login page and must authenticate again.
- **Team administration**: manage users, roles, permissions, audit logs, password resets, and account-level Bridge Connector settings.
- **Development and demos**: use the WISP lab to reproduce topology discovery, OSPF/BGP checks, and radio access-layer scenarios without real hardware.

## Development

The main local task surface is the `Makefile`.

Useful commands:

```bash
make dev              # Start backend, frontend, PostgreSQL, VictoriaMetrics, and VictoriaLogs
make logs             # Follow backend logs
make stop             # Stop the development stack
make clean            # Stop containers and remove dev volumes
make test             # Run backend unit tests inside compose
make backend-fast     # Backend vet, build, vulnerability scan, tests, and coverage gate
make frontend-fast    # Frontend install, Biome check, coverage, typecheck, and build
make browser-e2e      # Install Playwright Chromium and run browser E2E tests
make wisp-lab         # Start the WISP lab
make wisp-seed-all    # Seed WISP routers and radio access devices into Theia
make bridge-build-all # Build WinBox Bridge Connector binaries
```

Repository layout:

```text
cmd/
  theia/            Go backend entrypoint
  winbox-bridge/    local desktop Bridge Connector
  theia-scale-lab/  scale-lab utility
frontend/           React/Vite frontend
internal/           backend API, services, domain, repositories, workers, collectors
docker/             optional Prometheus/SNMP (--profile metrics) and WISP lab container assets
grafana/            optional external Grafana dashboard JSON and native import reference templates
scripts/            seed, validation, test, backup, and bridge helper scripts
vendors/            vendor capability definitions
docs/               project documentation and planning artifacts
```

Testing expectations depend on the scope of a change. Backend contract changes generally use `go test ./... -count=1` or `make backend-fast`. Frontend changes generally use `npm --prefix frontend run check`, `npm --prefix frontend run typecheck`, and focused or coverage Vitest runs. Cross-cutting browser workflows use `make browser-e2e`.

## Documentation

- [SETUP.md](SETUP.md): complete setup, configuration, deployment, API, bridge, and troubleshooting guide.
- [CONTRIBUTING.md](CONTRIBUTING.md): local development workflow, testing expectations, pull request guidance, and attribution notes.
- `frontend/e2e/`: browser workflow tests that document key UI behavior.
- `internal/repository/postgres/migrations/`: database schema history and runtime capabilities.

## License

Theia is licensed under the [Apache License 2.0](LICENSE).

The project attribution notice is provided in [NOTICE](NOTICE).

Copyright 2026 Lorenzo Oliva.
