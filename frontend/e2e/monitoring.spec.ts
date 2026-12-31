/**
 * Exercises the Native Monitoring Platform end-to-end against the live Go backend
 * and PostgreSQL store, covering Dashboards, Builder, Export, Grafana JSON Import,
 * Log Explorer (real 503 unconfigured state + scoped mocked stream/Live Tail + live
 * Saved Queries), Alerting (18 built-in rules, custom rule, silence, history, channels),
 * and Datasources.
 */
import { fileURLToPath } from 'node:url';
import { expect, type Page, test } from '@playwright/test';

const GRAFANA_FIXTURE_PATH = fileURLToPath(
  new URL('./fixtures/grafana-sample.json', import.meta.url),
);

const BUILTIN_DASHBOARD_TITLES = [
  'Device / MikroTik Operations',
  'Device Logs',
  'Theia Metrics',
  'Network Fleet Overview',
] as const;

async function csrfHeaders(page: Page): Promise<Record<string, string>> {
  const cookies = await page.context().cookies('http://127.0.0.1');
  const csrfCookie = cookies.find((cookie) => cookie.name === 'theia_csrf');
  expect(csrfCookie?.value).toBeTruthy();
  return { 'X-CSRF-Token': csrfCookie?.value ?? '' };
}

async function openMonitoringWorkspace(page: Page): Promise<void> {
  await page.goto('/');
  await page
    .getByTestId('workspace-shell-nav')
    .getByRole('button', { name: 'Monitoring', exact: true })
    .click();
  await expect(page.getByTestId('monitoring-workspace')).toBeVisible();
}

async function deleteIgnoring404(
  page: Page,
  path: string,
  headers: Record<string, string>,
): Promise<void> {
  const response = await page.request.delete(path, { headers });
  if (!response.ok() && response.status() !== 404) {
    throw new Error(`Cleanup DELETE ${path} failed with status ${response.status()}`);
  }
}

test.describe('Monitoring platform', () => {
  test('navigates to Monitoring workspace, lists built-in presets, and supports custom CRUD + Builder + Export', async ({
    page,
  }) => {
    const suffix = Date.now().toString(36);
    const dashboardTitle = `E2E Monitoring Dashboard ${suffix}`;
    const panelTitle = `E2E CPU Utilization ${suffix}`;
    let createdDashboardId: string | null = null;
    const queryRoutePattern = '**/api/v1/monitoring/query/{instant,range}';
    let queryRouteActive = false;

    try {
      await openMonitoringWorkspace(page);
      await expect(
        page.getByRole('heading', { name: 'Monitoring Dashboards', exact: true }),
      ).toBeVisible();

      // Verify all 4 built-in presets load live from PostgreSQL.
      for (const title of BUILTIN_DASHBOARD_TITLES) {
        await expect(page.getByRole('heading', { name: title, exact: true })).toBeVisible();
      }

      // Filter by Built-in scope and open a built-in preset.
      const scopeGroup = page.getByRole('group', { name: 'Dashboard scope' });
      await scopeGroup.getByRole('button', { name: 'Built-in', exact: true }).click();
      await expect(
        page.getByRole('heading', { name: 'Network Fleet Overview', exact: true }),
      ).toBeVisible();

      const fleetCard = page
        .locator('section')
        .filter({ has: page.getByRole('heading', { name: 'Network Fleet Overview', exact: true }) })
        .filter({ has: page.getByRole('button', { name: 'Open', exact: true }) })
        .last();
      await fleetCard.getByRole('button', { name: 'Open', exact: true }).click();
      await expect(page.getByTestId('dashboard-viewer')).toBeVisible();
      await expect(
        page.getByRole('heading', { name: 'Network Fleet Overview', exact: true }),
      ).toBeVisible();

      await page.getByRole('button', { name: 'Back', exact: true }).click();
      await expect(
        page.getByRole('heading', { name: 'Monitoring Dashboards', exact: true }),
      ).toBeVisible();

      // Create a custom dashboard in the Dashboard Builder.
      await page.getByRole('button', { name: 'New Dashboard', exact: true }).click();
      await expect(page.getByTestId('dashboard-viewer')).toBeVisible();
      await expect(page.getByTestId('dashboard-builder-grid')).toBeVisible();

      // Set unique custom dashboard title via Dashboard Settings modal.
      await page.getByRole('button', { name: 'Settings', exact: true }).click();
      const settingsDialog = page.getByRole('dialog');
      await expect(
        settingsDialog.getByRole('heading', { name: 'Dashboard Settings', exact: true }),
      ).toBeVisible();
      await settingsDialog.getByLabel(/^Title/).fill(dashboardTitle);
      await settingsDialog.getByRole('button', { name: 'Apply Settings', exact: true }).click();

      // Scope a query preview route ONLY for the panel preview in CI (no VictoriaMetrics).
      const nowMs = Date.now();
      await page.route(queryRoutePattern, async (route) => {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            datasource_id: 'system-vm',
            result_type: 'matrix',
            series: [
              {
                metric: { hostname: 'router-a' },
                values: [
                  [nowMs - 60_000, 32],
                  [nowMs, 41],
                ],
              },
            ],
            duration_ms: 4,
          }),
        });
      });
      queryRouteActive = true;

      // Add a row and a metrics panel.
      await page.getByRole('button', { name: 'Add Row', exact: true }).first().click();
      await expect(page.locator('[data-testid^="dashboard-builder-row-"]')).toHaveCount(1);

      await page.getByRole('button', { name: 'Add Panel', exact: true }).first().click();
      const panelModal = page.getByRole('dialog');
      await expect(panelModal.getByTestId('panel-editor-live-preview')).toBeVisible();
      await panelModal
        .getByPlaceholder('theia_device_cpu_utilization_percent')
        .fill('theia_device_cpu_utilization_percent');
      await panelModal.getByRole('tab', { name: 'Visualization', exact: true }).click();
      await panelModal.getByPlaceholder('Interface Throughput').fill(panelTitle);
      await panelModal.getByRole('button', { name: 'Apply Panel', exact: true }).click();

      // Save dashboard to live PostgreSQL.
      const createResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/dashboards' &&
          response.request().method() === 'POST',
      );
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      const createResponse = await createResponsePromise;
      expect(
        createResponse.ok(),
        `dashboard create returned ${createResponse.status()}`,
      ).toBeTruthy();
      const createdPayload = (await createResponse.json()) as { id?: string; title?: string };
      expect(createdPayload.id).toEqual(expect.any(String));
      expect(createdPayload.title).toBe(dashboardTitle);
      createdDashboardId = createdPayload.id as string;

      // Unroute query preview stub immediately after builder save.
      await page.unroute(queryRoutePattern);
      queryRouteActive = false;

      // Verify persistence across full browser reload and re-open from catalog.
      await page.reload();
      await page
        .getByTestId('workspace-shell-nav')
        .getByRole('button', { name: 'Monitoring', exact: true })
        .click();
      await expect(page.getByTestId('monitoring-workspace')).toBeVisible();

      await page.getByLabel('Search dashboards').fill(dashboardTitle);
      await expect(page.getByRole('heading', { name: dashboardTitle, exact: true })).toBeVisible();

      const customCard = page
        .locator('section')
        .filter({ has: page.getByRole('heading', { name: dashboardTitle, exact: true }) })
        .filter({ has: page.getByRole('button', { name: 'Open', exact: true }) })
        .last();
      await customCard.getByRole('button', { name: 'Open', exact: true }).click();
      await expect(page.getByTestId('dashboard-viewer')).toBeVisible();
      await expect(page.getByText(panelTitle)).toBeVisible();

      // Verify live export endpoint returns a valid native Theia dashboard envelope.
      const exportResponse = await page.request.get(
        `/api/v1/monitoring/dashboards/${encodeURIComponent(createdDashboardId)}/export`,
      );
      expect(exportResponse.ok(), `export returned ${exportResponse.status()}`).toBeTruthy();
      const exportEnvelope = (await exportResponse.json()) as {
        format?: string;
        version?: number;
        dashboard?: {
          title?: string;
          spec?: { panels?: Array<{ type?: string; title?: string }> };
        };
      };
      expect(exportEnvelope.format).toBe('theia.monitoring.dashboard');
      expect(exportEnvelope.version).toBe(1);
      expect(exportEnvelope.dashboard?.title).toBe(dashboardTitle);
      expect(exportEnvelope.dashboard?.spec?.panels?.length).toBeGreaterThanOrEqual(2);
    } finally {
      if (queryRouteActive) {
        await page.unroute(queryRoutePattern);
      }
      if (createdDashboardId) {
        const headers = await csrfHeaders(page);
        await deleteIgnoring404(
          page,
          `/api/v1/monitoring/dashboards/${encodeURIComponent(createdDashboardId)}`,
          headers,
        );
      }
    }
  });

  test('imports a Grafana JSON dashboard with preview and cleans up', async ({ page }) => {
    const suffix = Date.now().toString(36);
    const importedTitle = `E2E Imported Router Health ${suffix}`;
    const importedUid = `e2e-grafana-${suffix}`;
    let importedDashboardId: string | null = null;

    try {
      await openMonitoringWorkspace(page);
      await page.getByRole('button', { name: 'Import JSON', exact: true }).click();

      const importDialog = page.getByRole('dialog');
      await expect(
        importDialog.getByRole('heading', { name: 'Import Dashboard JSON', exact: true }),
      ).toBeVisible();

      await importDialog.locator('input[type="file"]').setInputFiles(GRAFANA_FIXTURE_PATH);

      const previewResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/dashboards/import/preview' &&
          response.request().method() === 'POST',
      );
      await importDialog.getByRole('button', { name: 'Preview Import', exact: true }).click();
      const previewResponse = await previewResponsePromise;
      expect(
        previewResponse.ok(),
        `import preview returned ${previewResponse.status()}`,
      ).toBeTruthy();

      await expect(importDialog.getByText('Grafana v38')).toBeVisible();
      await expect(importDialog.getByText('2/2')).toBeVisible();

      await importDialog.getByLabel(/^Title/).fill(importedTitle);
      await importDialog.getByLabel(/^UID/).fill(importedUid);

      const importResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/dashboards/import' &&
          response.request().method() === 'POST',
      );
      await importDialog.getByRole('button', { name: 'Import Dashboard', exact: true }).click();
      const importResponse = await importResponsePromise;
      expect(
        importResponse.ok(),
        `dashboard import returned ${importResponse.status()}`,
      ).toBeTruthy();

      const importPayload = (await importResponse.json()) as {
        dashboard?: { id?: string; title?: string };
      };
      expect(importPayload.dashboard?.id).toEqual(expect.any(String));
      importedDashboardId = importPayload.dashboard?.id as string;

      await expect(page.getByTestId('dashboard-viewer')).toBeVisible();
      await expect(page.getByRole('heading', { name: importedTitle, exact: true })).toBeVisible();
      await expect(page.getByText('Router CPU Utilization')).toBeVisible();
      await expect(page.getByText('Router Availability')).toBeVisible();
    } finally {
      if (importedDashboardId) {
        const headers = await csrfHeaders(page);
        await deleteIgnoring404(
          page,
          `/api/v1/monitoring/dashboards/${encodeURIComponent(importedDashboardId)}`,
          headers,
        );
      }
    }
  });

  test('shows real 503 VictoriaLogs unconfigured state, then renders Log Explorer, Live Tail SSE, and live Saved Queries', async ({
    page,
  }) => {
    const suffix = Date.now().toString(36);
    const savedQueryName = `E2E RouterOS Flaps ${suffix}`;
    let savedQueryId: string | null = null;

    const queryPattern = '**/api/v1/monitoring/logs/query';
    const histogramPattern = '**/api/v1/monitoring/logs/histogram';
    const aggregationsPattern = '**/api/v1/monitoring/logs/aggregations';
    const tailPattern = '**/api/v1/monitoring/logs/tail*';
    let routesInstalled = false;

    try {
      await openMonitoringWorkspace(page);
      await page.getByRole('tab', { name: 'Log Explorer', exact: true }).click();

      // First verify the real unmocked backend 503 (victorialogs_not_configured) empty state.
      await expect(page.getByText('VictoriaLogs is not configured')).toBeVisible();

      // Install narrowly scoped route handlers for VictoriaLogs endpoints only.
      const now = Date.now();
      const startIso = new Date(now - 3_600_000).toISOString();
      const endIso = new Date(now).toISOString();
      const summary = {
        filtered: 2,
        critical_error: 0,
        warning: 1,
        by_severity: { critical: 0, error: 0, warning: 1, info: 1, debug: 0 },
      };

      await page.route(queryPattern, async (route) => {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            entries: [
              {
                timestamp: new Date(now - 15_000).toISOString(),
                message: 'ether1 link down (peer wisp-core-02)',
                source_type: 'syslog',
                severity: 'warning',
                facility: 'local0',
                topic: 'interface',
                topics: ['interface', 'warning'],
                hostname: 'router-a',
                vendor: 'mikrotik',
                source_ip: '127.0.10.21',
                protocol: 'udp',
                stream_id: 'e2e-stream-1',
              },
              {
                timestamp: new Date(now - 45_000).toISOString(),
                message: 'neighbor 10.100.0.11 state Full on ether1',
                source_type: 'syslog',
                severity: 'info',
                facility: 'local0',
                topic: 'ospf',
                topics: ['ospf', 'route', 'info'],
                hostname: 'router-a',
                vendor: 'mikrotik',
                source_ip: '127.0.10.21',
                protocol: 'udp',
                stream_id: 'e2e-stream-2',
              },
            ],
            count: 2,
            has_more: false,
            truncated: false,
            duration_ms: 6,
            start: startIso,
            end: endIso,
            summary,
          }),
        });
      });

      await page.route(histogramPattern, async (route) => {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            start: startIso,
            end: endIso,
            step_seconds: 300,
            group_by: 'topic',
            timestamps: [
              new Date(now - 600_000).toISOString(),
              new Date(now - 300_000).toISOString(),
              endIso,
            ],
            series: [
              { key: 'interface', label: 'interface', values: [0, 0, 1], total: 1 },
              { key: 'ospf', label: 'ospf', values: [0, 1, 0], total: 1 },
            ],
            summary,
          }),
        });
      });

      await page.route(aggregationsPattern, async (route) => {
        await route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            start: startIso,
            end: endIso,
            summary,
            top_topics: [
              { key: 'interface', label: 'interface', count: 1 },
              { key: 'ospf', label: 'ospf', count: 1 },
            ],
            top_devices: [{ key: 'router-a', label: 'router-a', count: 2 }],
            severities: [
              { key: 'warning', label: 'warning', count: 1 },
              { key: 'info', label: 'info', count: 1 },
            ],
            facets: {
              topics: ['interface', 'ospf'],
              vendors: ['mikrotik'],
              severities: ['warning', 'info'],
            },
          }),
        });
      });

      await page.route(tailPattern, async (route) => {
        const liveEntry = {
          timestamp: new Date().toISOString(),
          message: '<pppoe-sub-e2e>: connected via live tail',
          source_type: 'syslog',
          severity: 'info',
          facility: 'local0',
          topic: 'pppoe',
          topics: ['pppoe', 'ppp', 'info'],
          hostname: 'router-a',
          vendor: 'mikrotik',
          source_ip: '127.0.10.21',
          protocol: 'udp',
          stream_id: 'e2e-tail-1',
        };
        await route.fulfill({
          status: 200,
          contentType: 'text/event-stream',
          headers: { 'Cache-Control': 'no-cache' },
          body: `event: connected\ndata: {}\n\nevent: log\ndata: ${JSON.stringify(liveEntry)}\n\n`,
        });
      });
      routesInstalled = true;

      // Refresh and verify RouterOS log stream renders.
      await page.getByRole('button', { name: 'Refresh logs', exact: true }).click();
      const scroller = page.getByTestId('log-stream-scroller');
      await expect(scroller).toBeVisible();
      await expect(scroller).toContainText('ether1 link down (peer wisp-core-02)');
      await expect(scroller).toContainText('neighbor 10.100.0.11 state Full on ether1');

      // Start Live Tail SSE and verify live entry appends.
      await page.getByRole('button', { name: 'Live Tail', exact: true }).click();
      await expect(scroller).toContainText('<pppoe-sub-e2e>: connected via live tail');
      await page.getByRole('button', { name: 'Stop Live Tail', exact: true }).click();

      // Exercise live PostgreSQL Saved Log Query create & delete.
      await page.getByRole('button', { name: 'Saved', exact: true }).click();
      await page.getByRole('button', { name: 'Save current', exact: true }).click();

      const saveDialog = page.getByRole('dialog');
      await expect(
        saveDialog.getByRole('heading', { name: 'Save Log Query', exact: true }),
      ).toBeVisible();
      await saveDialog.getByLabel(/^Query Name/).fill(savedQueryName);
      await saveDialog.getByLabel(/^Description/).fill('E2E saved log query verification');

      const saveQueryResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/logs/saved-queries' &&
          response.request().method() === 'POST',
      );
      await saveDialog.getByRole('button', { name: 'Save query', exact: true }).click();
      const saveQueryResponse = await saveQueryResponsePromise;
      expect(
        saveQueryResponse.ok(),
        `saved query create returned ${saveQueryResponse.status()}`,
      ).toBeTruthy();
      const savedQueryPayload = (await saveQueryResponse.json()) as { id?: string };
      expect(savedQueryPayload.id).toEqual(expect.any(String));
      savedQueryId = savedQueryPayload.id as string;

      await page.getByRole('button', { name: 'Saved', exact: true }).click();
      await expect(page.getByText(savedQueryName)).toBeVisible();

      const deleteQueryResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname ===
            `/api/v1/monitoring/logs/saved-queries/${encodeURIComponent(savedQueryId ?? '')}` &&
          response.request().method() === 'DELETE',
      );
      await page.getByRole('button', { name: `Delete saved query ${savedQueryName}` }).click();
      const deleteQueryResponse = await deleteQueryResponsePromise;
      expect(deleteQueryResponse.ok()).toBeTruthy();
      savedQueryId = null;
      await expect(page.getByText(savedQueryName)).toHaveCount(0);
    } finally {
      if (routesInstalled) {
        await page.unroute(queryPattern);
        await page.unroute(histogramPattern);
        await page.unroute(aggregationsPattern);
        await page.unroute(tailPattern);
      }
      if (savedQueryId) {
        const headers = await csrfHeaders(page);
        await deleteIgnoring404(
          page,
          `/api/v1/monitoring/logs/saved-queries/${encodeURIComponent(savedQueryId)}`,
          headers,
        );
      }
    }
  });

  test('lists 18 built-in alert rules and manages custom rule, silence, history, and channels live against PostgreSQL', async ({
    page,
  }) => {
    const suffix = Date.now().toString(36);
    const ruleName = `E2E High Router CPU ${suffix}`;
    const silenceComment = `E2E maintenance silence ${suffix}`;
    let createdRuleId: string | null = null;
    let createdSilenceId: string | null = null;

    try {
      await openMonitoringWorkspace(page);
      await page.getByRole('tab', { name: 'Alerts', exact: true }).click();
      const alertsView = page.getByTestId('monitoring-alerts-view');
      await expect(alertsView).toBeVisible();

      // Verify all 18 built-in alert rules load live from PostgreSQL.
      const rulesApiResponse = await page.request.get('/api/v1/monitoring/alerts/rules');
      expect(rulesApiResponse.ok()).toBeTruthy();
      const rulesApiPayload = (await rulesApiResponse.json()) as {
        items?: Array<{ is_builtin?: boolean; name?: string }>;
      };
      const builtinRules = (rulesApiPayload.items ?? []).filter((rule) => rule.is_builtin === true);
      expect(builtinRules.length).toBeGreaterThanOrEqual(18);

      await alertsView.getByRole('tab', { name: 'Rules', exact: true }).click();
      await expect(alertsView.getByText('DeviceDown', { exact: true })).toBeVisible();
      await expect(alertsView.getByText('HighCPU', { exact: true })).toBeVisible();

      // Create a custom metric alert rule live in PostgreSQL.
      await alertsView.getByRole('button', { name: 'New Rule', exact: true }).click();
      const ruleDialog = page.getByRole('dialog');
      await expect(
        ruleDialog.getByRole('heading', { name: 'New Alert Rule', exact: true }),
      ).toBeVisible();
      await ruleDialog.locator('#ar-name').fill(ruleName);
      await ruleDialog.locator('#ar-query').fill('theia_device_cpu_utilization_percent');

      const createRuleResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/alerts/rules' &&
          response.request().method() === 'POST',
      );
      await ruleDialog.getByRole('button', { name: 'Create Rule', exact: true }).click();
      const createRuleResponse = await createRuleResponsePromise;
      expect(
        createRuleResponse.ok(),
        `alert rule create returned ${createRuleResponse.status()}`,
      ).toBeTruthy();
      const createdRule = (await createRuleResponse.json()) as { id?: string };
      expect(createdRule.id).toEqual(expect.any(String));
      createdRuleId = createdRule.id as string;

      // Filter to the custom rule and toggle its enable/disable switch.
      await alertsView.getByLabel('Search alert rules').fill(ruleName);
      await expect(alertsView.getByText(ruleName, { exact: true })).toBeVisible();

      const disableSwitch = alertsView.getByRole('switch', {
        name: `Disable rule ${ruleName}`,
      });
      await expect(disableSwitch).toBeChecked();

      const toggleResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname ===
            `/api/v1/monitoring/alerts/rules/${encodeURIComponent(createdRuleId ?? '')}` &&
          response.request().method() === 'PUT',
      );
      await disableSwitch.click();
      const toggleResponse = await toggleResponsePromise;
      expect(toggleResponse.ok()).toBeTruthy();

      const enableSwitch = alertsView.getByRole('switch', {
        name: `Enable rule ${ruleName}`,
      });
      await expect(enableSwitch).not.toBeChecked();

      // Create and expire a silence in the Silences tab.
      await alertsView.getByRole('tab', { name: 'Silences', exact: true }).click();
      await alertsView.getByRole('button', { name: 'New Silence', exact: true }).first().click();

      const silenceDialog = page.getByRole('dialog');
      await expect(
        silenceDialog.getByRole('heading', { name: 'Create Alert Silence', exact: true }),
      ).toBeVisible();
      await silenceDialog.locator('#silence-rule').selectOption(createdRuleId);
      await silenceDialog.locator('#silence-comment').fill(silenceComment);

      const createSilenceResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/alerts/silences' &&
          response.request().method() === 'POST',
      );
      await silenceDialog.getByRole('button', { name: 'Create Silence', exact: true }).click();
      const createSilenceResponse = await createSilenceResponsePromise;
      expect(
        createSilenceResponse.ok(),
        `silence create returned ${createSilenceResponse.status()}`,
      ).toBeTruthy();
      const createdSilence = (await createSilenceResponse.json()) as { id?: string };
      expect(createdSilence.id).toEqual(expect.any(String));
      createdSilenceId = createdSilence.id as string;

      const silenceRow = alertsView.locator('tr', { hasText: silenceComment });
      await expect(silenceRow).toBeVisible();
      await silenceRow.getByRole('button', { name: 'Expire Now', exact: true }).click();

      const confirmDialog = page.getByRole('dialog');
      await expect(
        confirmDialog.getByRole('heading', { name: 'Expire Alert Silence', exact: true }),
      ).toBeVisible();
      const expireResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname ===
            `/api/v1/monitoring/alerts/silences/${encodeURIComponent(createdSilenceId ?? '')}` &&
          response.request().method() === 'DELETE',
      );
      await confirmDialog.getByRole('button', { name: 'Expire Now', exact: true }).click();
      const expireResponse = await expireResponsePromise;
      expect(expireResponse.ok()).toBeTruthy();
      createdSilenceId = null;
      await expect(alertsView.locator('tr', { hasText: silenceComment })).toHaveCount(0);

      // Verify History and Channels tabs load cleanly live against PostgreSQL.
      const historyResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/alerts/history' &&
          response.request().method() === 'GET',
      );
      await alertsView.getByRole('tab', { name: 'History', exact: true }).click();
      expect((await historyResponsePromise).ok()).toBeTruthy();
      await expect(
        alertsView.getByRole('heading', { name: 'History Events', exact: true }),
      ).toBeVisible();

      const channelsResponsePromise = page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === '/api/v1/monitoring/alerts/channels' &&
          response.request().method() === 'GET',
      );
      await alertsView.getByRole('tab', { name: 'Channels', exact: true }).click();
      expect((await channelsResponsePromise).ok()).toBeTruthy();
      await expect(
        alertsView.getByRole('heading', { name: 'Configured Channels', exact: true }),
      ).toBeVisible();
    } finally {
      if (createdSilenceId || createdRuleId) {
        const headers = await csrfHeaders(page);
        try {
          if (createdSilenceId) {
            await deleteIgnoring404(
              page,
              `/api/v1/monitoring/alerts/silences/${encodeURIComponent(createdSilenceId)}`,
              headers,
            );
          }
        } finally {
          if (createdRuleId) {
            await deleteIgnoring404(
              page,
              `/api/v1/monitoring/alerts/rules/${encodeURIComponent(createdRuleId)}`,
              headers,
            );
          }
        }
      }
    }
  });

  test('verifies Datasources tab renders bundled system VictoriaMetrics and VictoriaLogs datasources live', async ({
    page,
  }) => {
    await openMonitoringWorkspace(page);
    await page.getByRole('tab', { name: 'Datasources', exact: true }).click();

    await expect(
      page.getByRole('heading', { name: 'Monitoring Datasources', exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole('heading', { name: 'Metrics Datasources', exact: true }),
    ).toBeVisible();
    await expect(
      page.getByRole('heading', { name: 'Logs Datasources', exact: true }),
    ).toBeVisible();

    const dsResponse = await page.request.get('/api/v1/monitoring/datasources');
    expect(dsResponse.ok()).toBeTruthy();
    const dsPayload = (await dsResponse.json()) as {
      items?: Array<{ type?: string; is_system?: boolean; name?: string }>;
    };
    const systemVM = (dsPayload.items ?? []).find(
      (ds) => ds.is_system === true && ds.type === 'victoriametrics',
    );
    const systemVL = (dsPayload.items ?? []).find(
      (ds) => ds.is_system === true && ds.type === 'victorialogs',
    );
    expect(systemVM).toBeDefined();
    expect(systemVL).toBeDefined();

    await expect(page.getByText('VictoriaMetrics', { exact: true }).first()).toBeVisible();
    await expect(page.getByText('VictoriaLogs', { exact: true }).first()).toBeVisible();
    await expect(page.getByText('System (Bundled)', { exact: true })).toHaveCount(2);
  });
});
