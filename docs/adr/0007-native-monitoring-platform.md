---
status: accepted
---

# Native monitoring platform for metrics, device logs, dashboards, and alerting

Theia will operate as a complete native monitoring platform for ISP and WISP fleets scaling to 1,500–5,000+ managed devices, replacing external Grafana, Prometheus/SNMP-exporter, and Loki/Promtail deployments as the default observability stack while preserving optional read integration with existing external Prometheus and Loki servers.

## Storage separation and Instance Backup boundary

Bundled single-node **VictoriaMetrics** (time-series metrics) and **VictoriaLogs** (device and application logs) will be provisioned by default alongside PostgreSQL across development Compose, production Compose, and managed `theia-admin` Docker and Kubernetes Helm deployments, each with dedicated persistent volumes/PVCs and configurable retention targeting 90+ days. Legacy Prometheus and `snmp_exporter` services remain available only behind an optional profile.

PostgreSQL 18 remains strictly the configuration and control-plane store for the Theia Instance: declarative dashboard definitions, Multi-Datasource configurations (with credentials encrypted through the existing `Credential Encryption Key` keyring), alert rules, maintenance silences, encrypted notification channels, syslog receiver settings, saved log/metric queries, and auto-pruned alert history (default 90-day retention). Raw time-series data in VictoriaMetrics and raw logs in VictoriaLogs are explicitly excluded from `Instance Backup` archives so database dumps stay within existing archive quotas and creation-time `Instance Restore` verification remains fast.

## Unified collection without double SNMP polling

Theia's existing vendor-driven SNMP collectors (`internal/vendor/` and `vendor_configs`) become the single authoritative collection path for managed devices, eliminating duplicate SNMP polling from external `snmp_exporter` instances. Collectors are extended to cover full MikroTik and standard MIB parity with the reference dashboards under `grafana/` — including voltage (`mtxrHlVoltage`), RouterOS v6 and v7 (`mtxrGaugeTable`) thermal/voltage sensors, interface link-downs, and Rx/Tx FCS errors — and emit a canonical multi-vendor metric schema (`theia_device_*`, `theia_interface_*`) labelled with stable identifiers (`device_id`, `hostname`, `ip`, `vendor`, `if_name`, `if_type`). Theia's internal `/metrics` instrumentation is ingested unchanged to preserve 1:1 parity with `Theia Metrics`.

To protect ISP-scale fleets (1,500–5,000+ devices), sampling cadence stays differentiated by device poll class, high-cardinality dynamic interfaces such as `<pppoe-*>` are gated per device/profile with explicit regex and max-series guardrails, and writes to VictoriaMetrics use an asynchronous bounded protobuf+Snappy `remote_write` batch writer exposing queue and drop metrics on `/metrics` so storage slowness never blocks the SNMP scheduler. Because automatic downsampling is a VictoriaMetrics Enterprise feature, open-source single-node deployments rely on compressed raw 90d+ retention paired with backend-managed area/fleet rollup series for fast long-range fleet queries.

## Native Syslog receiver and NOC Log Explorer

The backend embeds a native UDP and TCP Syslog receiver supporting RFC 3164, RFC 5424, and structured MikroTik RouterOS topic/severity parsing (`topics[]`, normalized `severity`, `facility`, `source_ip`, matched `device_id` and `vendor` against `devices` and `device_addresses`). High-throughput ingestion uses tuned UDP socket buffers (`SO_RCVBUF`), a parser worker pool decoupled from socket reads, per-source-IP token-bucket rate limiting, a configurable unknown-IP policy (drop or CIDR allowlist), and bounded gzipped JSONLine batch writes to VictoriaLogs. Structured Theia backend application logs may optionally be ingested into VictoriaLogs under admin-only visibility.

The NOC Log Explorer supports full parity with the MikroTik logs reference dashboard while adding multi-device, operational Area, saved Map, Vendor, and fleet-wide scoping, aggregations by device/topic/severity, saved queries, CSV/JSON export, chart-to-log time-range correlation, and real-time Live Tail delivered over a dedicated SSE/WebSocket endpoint decoupled from the Topology Canvas runtime WebSocket.

## Multi-Datasource registry, dashboards, and frontend stack

A Grafana-style Multi-Datasource registry in PostgreSQL ships with two preconfigured bundled system datasources (VictoriaMetrics and VictoriaLogs) and allows administrators to register additional external Prometheus, VictoriaMetrics, Loki, and VictoriaLogs backends with encrypted authentication secrets while keeping `prometheus_url` compatible. All browser queries flow through a backend query proxy enforcing SSRF validation, timeouts, cancellation, and server-side `maxDataPoints` auto-step sizing.

Dashboards are persisted declaratively in PostgreSQL with four versioned read-only built-in presets (`Device / MikroTik Operations`, `Device Logs`, `Theia Metrics`, and `Network Fleet Overview`), an interactive drag-and-resize Dashboard Builder (`react-grid-layout`) with visual and raw PromQL/LogsQL editors, template variables, preset cloning, native JSON export/import, and a best-effort Grafana JSON importer for standard Prometheus/Loki dashboards with explicit warnings for unsupported fields. Existing external Grafana link profiles remain available as a non-breaking optional fallback.

Monitoring surfaces live under a single new top-level `Monitoring` navigation rail entry (Dashboards, Metrics Explorer, Log Explorer, Alerts, Datasources) while keeping the Topology Canvas permanently mounted, supplemented by one-click contextual drill-downs and inline historical sparklines/recent log previews inside `DeviceDetailsPanel` and `LinkDetailsPanel`, and linking `Theia Metrics` from `AdminDashboard` Overview. Visualizations use tree-shaken Apache ECharts on Canvas plus native React components for Stat, Table, BarGauge, and virtualized Logs — covering `timeseries` (dual-axis, stacked, bars, thresholds, brush zoom, crosshair sync), `stat`, `gauge`, `state-timeline`, `table`, `heatmap`, `barchart`, `bargauge`, and `logs` — with `IntersectionObserver` viewport lazy-loading and strict adherence to `DESIGN.md` (Mineral Slate dark and Birch Paper light tokens, WCAG AA contrast, `JetBrains Mono` tabular numerals, zero blur/glow, and English UI copy per `PRODUCT.md`).

## Native alerting and RBAC

Because VictoriaMetrics single-node does not evaluate alert rules independently, the Go backend embeds a native alerting engine evaluating UI-configurable PromQL metric rules and VictoriaLogs count/pattern rules with pending durations, silences/maintenance windows, auto-pruned PostgreSQL incident history, and outbound notification channels (Webhook, Telegram, Email/SMTP, Slack) with encrypted secrets. The 18 existing device and runtime rules in `docker/prometheus/alert_rules.yml` are seeded as built-in presets while passive reads from optional external Prometheus servers remain supported.

Granular permissions extend the five built-in roles (all editable per role in Admin -> Roles): `monitoring:read` and `logs:read` for all authenticated roles (`viewer`+), `dashboards:write` and `alerts:manage` for `manager`+, and `datasources:manage` (external datasources, notification channels, syslog settings) plus `monitoring:system:read` (`Theia Metrics` and backend application logs) for `admin` and `super_admin`.

## Phased delivery and verification

Implementation is tracked across seven vertical milestones (`#437`–`#443`): (1) bundled VictoriaMetrics/VictoriaLogs stack, extended SNMP collection, and async `remote_write`; (2) native Syslog receiver and NOC Log Explorer with Live Tail; (3) encrypted Multi-Datasource registry, secure query proxy, and Metrics Explorer; (4) declarative dashboard engine, ECharts Canvas suite, 4 built-in presets, and inline inspector previews; (5) Dashboard Builder and best-effort Grafana JSON importer; (6) native alerting engine and notifications; and (7) `theia-admin` Docker/Kubernetes provisioning, WISP lab syslog simulator, Playwright E2E coverage, and 1,500–5,000+ device scale-lab verification.

Related decisions: [guided, portable deployment and instance maintenance](0001-guided-portable-instance-maintenance.md), [encrypted instance backups](0002-encrypted-instance-backups-with-recovery-key.md), and [managed secret rotation and legacy transition](0006-managed-secret-rotation-and-legacy-transition.md).
