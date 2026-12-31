# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

- **Primary users:** ISP and WISP NOC operators and field network engineers managing MikroTik and mixed-vendor networks. They operate primarily on desktop workstations during continuous monitoring, topology navigation, and outage triage, with occasional on-call checks from tablet or mobile devices.
- **Secondary users:** Theia Instance administrators responsible for RBAC users and roles, credential and SNMP profiles, system settings, node onboarding, and Instance Backup / Instance Restore operations.

## Product Purpose

Theia makes live network topology, runtime health, Device Backups, and audited vendor access visible and actionable in a single web workspace so operators do not jump between spreadsheets, separate monitoring dashboards, terminal sessions, and vendor tools.

Success means an operator can orient themselves on a live topology map within seconds, spot degraded or down devices and links unambiguously, inspect interface/runtime telemetry, run or inspect backups, and launch WinBox securely from the same operational flow.

## Positioning

Topology-first network operations for MikroTik and ISP/WISP environments: an interactive live topology canvas backed by SNMP/LLDP/CDP discovery and real-time WebSocket runtime overlays, unified with SSH/SFTP Device Backups, RBAC and audit trails, guided Instance Backup and Instance Restore, and per-user audited local WinBox launches via the Bridge Connector—instead of dashboard-first monitoring or legacy desktop-only tools.

## Operating Context

- **Daily workflows:** Continuous NOC topology observation, incident and link-fault triage, native Monitoring workflows (dashboards, Metrics Explorer, Log Explorer with Live Tail, and alerting), SNMP/LLDP discovery and node import, saved-map and operational-area curation, manual and bulk SSH/SFTP Device Backups, audited WinBox launches via local Bridge Connector, and optional external Grafana/Loki dashboards.
- **Application surfaces:**
  - Authentication flow (login, forced first-login password change, token password reset)
  - Topology Canvas (primary live map, stays mounted across view switches; semantic zoom, overlays, toolbar, search, alerts, device/link inspection and edit side panels, context menus, zoom controls)
  - Topology Hub (saved maps management, map-local area summaries and management)
  - Monitoring (native Dashboards with built-in presets, builder, and Grafana JSON import/export; Metrics Explorer; Log Explorer with Live Tail SSE and saved queries; Alerts with rules, silences, history, and notification channels; Datasources)
  - Devices Dashboard (searchable/filterable device inventory, unassigned devices, SSH credentials, Device Backups, config viewer, bulk backups, vendor settings)
  - Admin Dashboard (overview metrics, users, RBAC roles and permissions, audit logs, system settings, node import, Instance Backups)
  - User Settings (account profile, password, timezone/locale, Bridge Connector setup and secret lifecycle)
  - Instance Maintenance status page (`maintenance.html`)

## Capabilities and Constraints

- **Technical runtime:** Existing React 19, TypeScript, Vite, Tailwind CSS v4, `@xyflow/react`, and `d3-force` frontend backed by a Go REST (`/api/v1`) and WebSocket (`/api/v1/ws`) server with PostgreSQL persistence.
- **Dual-theme requirement:** Both Dark and Light modes are mandatory, with persisted user/system preference (`theia-theme`) and zero flash of wrong theme on initial load.
- **Responsive scope:** Desktop-first ergonomics optimized for dense NOC operations, while keeping core monitoring, navigation, and triage workflows fully usable on tablet and mobile viewports.
- **Language:** English (`en`) interface copy only; multilingual i18n is out of scope.
- **Domain terminology:** Preserve canonical terms from `GLOSSARY.md` (`Theia Instance`, `Device Backup`, `Instance Backup`, `Instance Restore`, `Recovery Key`, `Recovery File`, `Credential Encryption Key`, `Safety Snapshot`).
- **Canvas performance invariants:** Topology canvas remains mounted across view switches to preserve React Flow and WebSocket state; semantic zoom bands and active-interaction performance optimizations must keep topologies of 300+ nodes smooth.
- **Quality gates:** All frontend changes must pass Biome checks, Vitest unit and coverage thresholds, TypeScript typechecks, production build, and Playwright browser E2E tests.

## Brand Commitments

- **Name:** Theia (`THEIA`).
- **Preserved mark:** Preserve the existing hexagonal moon-and-rays emblem (`frontend/public/branding/theia-icon.png`) and matching icon set (`frontend/public/favicon.ico`, `frontend/public/favicon-32x32.png`, `frontend/public/apple-touch-icon.png`, and `assets/branding/`).
- **Voice:** Direct, technical, operational English for network engineers—clear terminology and actionable labels without marketing fluff.

## Evidence on Hand

- **Production application codebase:** `frontend/src/`, `internal/`, and `cmd/` containing real API contracts, WebSocket payloads, and operational workflows.
- **Brand assets:** `frontend/public/branding/theia-icon.png`, `assets/branding/`, and `docs/assets/theia-presentation.png`.
- **Repeatable demo and test environments:** Docker WISP lab (`make wisp-lab`, `make wisp-seed-all`) simulating 10 MikroTik-style routers plus radio access AP/CPE layers, scale-lab fixtures (`cmd/theia-scale-lab`), and Playwright E2E fixtures (`frontend/e2e/`).
- **Do not fabricate:** External customer logos, testimonials, uptime claims, pricing, or unverified production fleet statistics.

## Product Principles

1. **Topology is the operational center:** The live map stays fast, legible, and immediately reachable while every inventory table, side panel, and admin screen connects back to it seamlessly.
2. **Signal over chrome:** Reachability, link degradation, and alert severity must scan immediately without decorative clutter competing against live telemetry.
3. **One coherent system across every surface:** Canvas controls, floating panels, dialogs, tables, settings, and admin tools must speak one unified interaction and component language.
4. **Safe, unmistakable actionability:** Permissions, destructive confirmations, credential handling, WinBox launches, and Instance Restore flows must make state and consequences explicit.
5. **Built for real NOC endurance:** Support long desktop monitoring sessions in both dark and light rooms, full keyboard ergonomics, dense technical readability, and dependable on-call mobile access.

## Accessibility & Inclusion

- **Contrast standard:** WCAG AA compliance across both Dark and Light modes.
- **Color-blind-safe operational status:** Network and device states (`up`/OK, `down`/critical, `warning`, `probing`, `unknown`) must never rely on color hue alone—pair color with distinct icons, labels, shapes, or contrast cues.
- **Assistive and motion support:** Complete keyboard navigation, clear focus indicators, semantic ARIA roles/regions, and respect for `prefers-reduced-motion`.
