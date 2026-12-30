---
version: 1
slug: "frontend-src-app-tsx"
primary_target: "frontend/src/App.tsx"
related_targets: ["frontend/src/index.css","frontend/src/components/NavigationPill.tsx","frontend/src/components/Canvas.tsx","frontend/src/components/topology-hub/TopologyHub.tsx","frontend/src/components/Dashboard.tsx","frontend/src/components/AdminDashboard.tsx","frontend/src/components/settings/UserSettingsPage.tsx","frontend/src/components/AuthGate.tsx","frontend/public/maintenance.html"]
---

# Surface Brief: Theia Operational Workspace

- **Scope:** Full-application design system and UI/UX redesign across Authentication, Global Workspace Shell, Topology Canvas and HUD/inspector panels, Topology Hub, Devices Dashboard, Admin Dashboard, User Settings, and Instance Maintenance.
- **Mode:** Operate
- **Audience:** ISP/WISP NOC operators, MikroTik field network engineers, and Theia Instance administrators (desktop-first with full on-call mobile/tablet usability).
- **Job:** Monitor live network topology, triage faults immediately, inspect telemetry, manage Device Backups and Instance Backups, administer RBAC/settings, and launch audited local WinBox sessions from one consistent workspace.
- **Constraints:** Preserve Theia name and hexagonal moon-and-rays mark (`frontend/public/branding/theia-icon.png`), mandatory Dark + Light modes (WCAG AA), color-blind-safe operational status cues (color + shape + label), English operational copy, self-hosted fonts (`Inter Variable` + `JetBrains Mono Variable`), always-mounted Topology Canvas with 300+ node performance invariants, existing keyboard shortcuts, and full Vitest/Biome/TypeScript/Playwright E2E green gates.

## Direction contract

- **THESIS:** Theia owns a Scandinavian municipal-utility specification-sheet workspace—a committed deep-pine navigation rail paired with hairline-ruled operational surfaces where live topology and telemetry read with cartographic precision. It refuses the neon-on-black glassmorphic floating-pill NOC trope and generic SaaS card clutter.
- **OWN-WORLD:** Committed deep-pine navigation shell (`#152922`) in both Dark (`#101514` mineral slate) and Light (`#F3F5F2` birch paper) modes; verdigris primary (`#3CC496` / `#0D7554`) anchored to Theia's hexagonal mark; color-blind-safe geometric status tokens (circle Up, triangle Warning, diamond Probing, octagon-cross Down); 1px architectural hairlines; zero decorative blur/glow; self-hosted `Inter Variable` + tabular `JetBrains Mono Variable`; unified `components/ui` primitives across every screen.
- **STORY:** An operator lands directly in the live topology workspace, reads fleet health and map/area context in the compact 48px top bar, spots degraded/down nodes instantly by color+shape+focus isolation, inspects specs/interfaces/backups or launches WinBox in the docked hairline inspector drawer, and navigates seamlessly to Hub, Devices, Admin, or Settings without visual or behavioral drift.
- **FIRST VIEWPORT:** Slim persistent deep-pine left rail (56px / 220px expandable) with Theia mark, primary views, theme toggle, and user menu; 48px top context bar with MapSelector, Area pills, live fleet-status strip, Search (`Ctrl+K`), and Alerts; full-bleed live Topology Canvas occupying >88% of viewport with minimal corner HUD controls and docked right-hand Hairline Spec-Sheet Inspector drawer.
- **FORM:** Pine Spec Sheet (Nordic Architectural & Municipal Utility Drawings, DIN 1451 lineage — grounded candidate 3 of 7, raised with tabular alignment, explicit Area territory markers, map chrome elimination, focus isolation, and auditable ruled status stamps); `seed:7d24f4ca63e356e7`.
- **FINISH:** "unreviewed and undocumented is unfinished; this build ends with the finish review, the verdict, DESIGN.md, and every shipping raster carrying its provenance"
