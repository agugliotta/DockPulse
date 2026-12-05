import { expect, test } from '@playwright/test';

const agent = {
  id: 'lxc-101',
  name: 'media-lxc',
  base_url: 'http://10.0.0.101:9090',
  version: '0.1.0',
  read_only: false,
  status: 'healthy',
  last_heartbeat: new Date().toISOString(),
  last_sync: new Date().toISOString()
};
const container = {
  id: 'lxc-101:abc',
  agent_id: 'lxc-101',
  docker_id: 'abc',
  name: 'immich-server',
  image: 'ghcr.io/immich-app/immich-server:v1.2',
  tag: 'v1.2',
  current_digest: 'sha256:aaa',
  remote_digest: 'sha256:bbb',
  update_available: true,
  detection_method: 'registry-manifest-digest',
  runtime_status: 'running',
  management_kind: 'compose',
  compose_project: 'immich',
  compose_service: 'server',
  compose_working_dir: '/opt/stacks/immich',
  labels: {},
  ignored: false,
  protected: false,
  sensitive: false,
  manageable: true,
  last_sync: new Date().toISOString()
};
const preflight = {
  container_id: container.id,
  agent_id: container.agent_id,
  scope: 'service',
  can_dry_run: true,
  can_update: true,
  checks: [
    { key: 'scope', label: 'Update scope', status: 'pass', message: 'Scope service is valid.' },
    { key: 'agent_status', label: 'Agent connectivity', status: 'pass', message: 'Agent is online.' },
    { key: 'agent_mode', label: 'Agent mode', status: 'pass', message: 'Agent is writable.' }
  ]
};

test.beforeEach(async ({ page }) => {
  await page.route('**/api/v1/**', async (route) => {
    const url = new URL(route.request().url());
    const path = url.pathname;
    if (path === '/api/v1/health')
      return route.fulfill({ json: { status: 'ok', service: 'dockpulse-control', version: '0.3.3' } });
    if (path === '/api/v1/agents') return route.fulfill({ json: [agent] });
    if (path === '/api/v1/containers') return route.fulfill({ json: [container] });
    if (path === '/api/v1/batches') return route.fulfill({ json: [] });
    if (path === '/api/v1/jobs') return route.fulfill({ json: [] });
    if (path === `/api/v1/containers/${container.id}`) return route.fulfill({ json: container });
    if (path === `/api/v1/containers/${container.id}/preflight`) return route.fulfill({ json: preflight });
    if (path.endsWith('/dry-run'))
      return route.fulfill({
        status: 202,
        json: { id: 'job-1', dry_run_plan: 'Pull immutable manifest(s)\nReconcile Compose service' }
      });
    return route.fulfill({ status: 404, json: { error: `unmocked ${path}` } });
  });
});

test('sidebar shows the running control version and verifies connectivity', async ({ page }) => {
  let connected = true;
  await page.route('**/api/v1/health', (route) =>
    connected
      ? route.fulfill({ json: { status: 'ok', service: 'dockpulse-control', version: '0.3.5' } })
      : route.fulfill({ status: 503, json: { error: 'Unavailable' } })
  );
  await page.clock.install();
  await page.goto('/');
  const indicator = page.getByRole('link', { name: 'Control connection and installed version' });
  await expect(indicator).toContainText('Control online');
  await expect(indicator).toContainText('0.3.5');
  await expect(indicator).toHaveAttribute('href', '/system');
  connected = false;
  await page.clock.runFor(30000);
  await expect(indicator).toContainText('Control unreachable');
  await expect(indicator).toContainText('Version unavailable');
  await expect(indicator).not.toHaveClass(/online/);
  connected = true;
  await page.clock.runFor(30000);
  await expect(indicator).toContainText('Control online');
  await expect(indicator).toContainText('0.3.5');
});

test('operator sees fleet posture and can preview changes without blocking update', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'System overview' })).toBeVisible();
  const workload = page.getByRole('link', { name: 'immich-server' });
  await expect(workload).toBeVisible();
  await workload.click();
  await expect(page.getByRole('heading', { name: 'immich-server' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Update now' })).toBeEnabled();
  await page.getByRole('button', { name: 'Preview changes' }).click();
  await expect(page.getByRole('heading', { name: 'Preview changes' })).toBeVisible();
  await expect(page.getByText('Reconcile Compose service')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Update now' })).toBeEnabled();
});

test('missing digests show unknown freshness across inventory and details', async ({ page }) => {
  const unknown = { ...container, remote_digest: '', update_available: false };
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === '/api/v1/containers' || path === `/api/v1/agents/${agent.id}/containers`)
      return route.fulfill({ json: [unknown] });
    if (path === `/api/v1/containers/${container.id}`) return route.fulfill({ json: unknown });
    if (path === `/api/v1/agents/${agent.id}`) return route.fulfill({ json: agent });
    return route.fallback();
  });
  for (const path of ['/containers', `/containers/${container.id}`, `/agents/${agent.id}`]) {
    await page.goto(path);
    await expect(page.getByText('Freshness unknown', { exact: true })).toBeVisible();
    await expect(page.getByText('Current', { exact: true })).toHaveCount(0);
    if (path === `/containers/${container.id}`) {
      await expect(
        page.getByText('Could not compare the installed image with the registry.', { exact: false })
      ).toBeVisible();
    }
  }
});

test('image details explain the comparison and keep diagnostic IDs readable on desktop and mobile', async ({
  page
}) => {
  let matches = false;
  const local = `sha256:${'a'.repeat(64)}`;
  const remote = `sha256:${'b'.repeat(64)}`;
  const dockerID = 'c'.repeat(64);
  await page.route(`**/api/v1/containers/${container.id}`, (route) =>
    route.fulfill({
      json: {
        ...container,
        current_digest: local,
        remote_digest: matches ? local : remote,
        update_available: !matches,
        docker_id: dockerID
      }
    })
  );
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 1000 });
    await page.goto(`/containers/${container.id}`);
    const card = page
      .locator('section.panel')
      .filter({ has: page.getByRole('heading', { name: 'Image & runtime' }) });
    await expect(
      card.getByText('The registry image differs from the installed image.', { exact: false })
    ).toBeVisible();
    const summary = card.locator('summary');
    const fingerprint = card.getByText(local, { exact: true });
    await expect(fingerprint).toBeHidden();
    const cardBox = await card.boundingBox();
    const summaryBox = await summary.boundingBox();
    expect(summaryBox!.x - cardBox!.x).toBeGreaterThanOrEqual(16);
    await summary.click();
    await expect(fingerprint).toBeVisible();
    await expect(card.getByText(dockerID, { exact: true })).toBeVisible();
    await expect(card.getByText('registry-manifest-digest', { exact: true })).toHaveCount(0);
    expect(await card.evaluate((element) => element.scrollWidth <= element.clientWidth)).toBe(true);
    await summary.click();
    await expect(fingerprint).toBeHidden();
  }
  matches = true;
  await page.reload();
  await expect(
    page.getByText('The installed image matches the registry image at the last check.', { exact: true })
  ).toBeVisible();
});

test('zero counts have zero-width analytics bars', async ({ page }) => {
  await page.route('**/api/v1/jobs?*', (route) =>
    route.fulfill({
      json: [
        {
          id: 'job-1',
          action: 'update',
          status: 'succeeded',
          target_key: 'app',
          created_at: new Date().toISOString()
        }
      ]
    })
  );
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Agent health' })).toBeVisible();
  const bars = page.locator('.metric-fill.danger');
  await expect(bars).toHaveCount(2);
  for (const bar of await bars.all()) await expect(bar).toHaveCSS('width', '0px');
});

test('terminal status events refresh the job page', async ({ page }) => {
  let reads = 0;
  const job = {
    id: 'job-1',
    action: 'update',
    status: 'running',
    target_key: 'app',
    requested_by: 'test',
    created_at: new Date().toISOString()
  };
  await page.route('**/api/v1/jobs/job-1**', (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith('/logs')) return route.fulfill({ json: [] });
    if (path.endsWith('/events'))
      return route.fulfill({
        contentType: 'text/event-stream',
        body: `id: 1\nevent: log\ndata: ${JSON.stringify({ id: 1, job_id: job.id, level: 'info', message: 'Job status: succeeded', created_at: job.created_at })}\n\n`
      });
    reads++;
    return route.fulfill({ json: { ...job, status: reads === 1 ? 'running' : 'succeeded' } });
  });
  await page.goto('/jobs/job-1');
  await expect(page.locator('.page-head .status')).toHaveText('succeeded');
});

test('browser tab loads the DockPulse favicon', async ({ page, request }) => {
  await page.goto('/');
  const icon = page.locator('link[rel="icon"]');
  await expect(icon).toHaveAttribute('type', 'image/svg+xml');
  const href = await icon.getAttribute('href');
  expect(href).toBeTruthy();
  const response = await request.get(href!);
  expect(response.ok()).toBeTruthy();
  expect(response.headers()['content-type']).toContain('image/svg+xml');
  expect(await response.text()).toContain('<svg');
});

test('system distinguishes installed versions, stable release and update actions', async ({ page }) => {
  await page.route('**/api/v1/system', (route) =>
    route.fulfill({
      json: {
        version: '0.3.3',
        target_version: 'latest',
        release: { version: '0.4.0', tag: 'control-v0.4.0', checked_at: new Date().toISOString() },
        agent_release: { version: '0.3.5', tag: 'agent-v0.3.5', checked_at: new Date().toISOString() },
        agents: [
          { ...agent, version: '0.3.3' },
          { ...agent, id: 'current', name: 'current-agent', version: 'v0.3.5' },
          { ...agent, id: 'ahead', name: 'ahead-agent', version: '0.3.10' },
          { ...agent, id: 'dev', name: 'dev-agent', version: 'dev', read_only: true },
          { ...agent, id: 'offline', name: 'offline-agent', version: '0.3.3', status: 'offline' }
        ]
      }
    })
  );
  await page.goto('/system');
  await expect(page.locator('.stat').filter({ hasText: 'Installed control version' })).toContainText('0.3.3');
  await expect(page.locator('.stat').filter({ hasText: 'Installed control version' })).toContainText(
    'Update available'
  );
  await expect(page.getByRole('link', { name: 'Release notes', exact: true })).toHaveAttribute(
    'href',
    'https://github.com/agugliotta/DockPulse/releases/tag/control-v0.4.0'
  );
  const old = page.getByRole('row').filter({ hasText: 'media-lxc' });
  await expect(old).toContainText('Update available');
  await expect(old.getByRole('button', { name: 'Update to 0.3.5' })).toBeEnabled();
  await expect(page.getByRole('row').filter({ hasText: 'current-agent' })).toContainText('Up to date');
  await expect(page.getByRole('button', { name: 'At target version' })).toBeDisabled();
  await expect(page.getByRole('row').filter({ hasText: 'ahead-agent' })).toContainText(
    'Ahead of stable release'
  );
  await expect(page.getByRole('button', { name: 'Target is older' })).toBeDisabled();
  for (const name of ['dev-agent', 'offline-agent']) {
    await expect(page.getByRole('row').filter({ hasText: name }).getByRole('button')).toBeDisabled();
  }
  await page.route(`**/api/v1/agents/${agent.id}/self-update`, async (route) => {
    expect(route.request().postDataJSON()).toEqual({ confirm: true, target_version: '0.3.5' });
    await route.fulfill({ status: 409, json: { error: 'Self-update is disabled on this host' } });
  });
  await old.getByRole('button').click();
  await expect(page.getByText('Self-update is disabled on this host')).toBeVisible();
});

test('system does not claim freshness when the release check fails', async ({ page }) => {
  await page.route('**/api/v1/system', (route) =>
    route.fulfill({
      json: {
        version: '0.3.3',
        target_version: 'latest',
        agents: [{ ...agent, version: '0.3.3' }],
        release: {
          version: '',
          checked_at: new Date().toISOString(),
          error: 'Could not check the latest release. Try again shortly.'
        }
      }
    })
  );
  await page.goto('/system');
  await expect(page.getByText('Could not check the latest release.', { exact: false })).toBeVisible();
  await expect(page.getByText('Up to date', { exact: true })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Version unverified' })).toBeDisabled();
});

test('system respects a pinned target even when a newer release exists', async ({ page }) => {
  await page.route('**/api/v1/system', (route) =>
    route.fulfill({
      json: {
        version: '0.3.3',
        target_version: '0.3.3',
        agents: [{ ...agent, version: '0.3.3' }],
        release: { version: '0.4.0', tag: 'control-v0.4.0', checked_at: new Date().toISOString() },
        agent_release: { version: '0.3.5', tag: 'agent-v0.3.5', checked_at: new Date().toISOString() }
      }
    })
  );
  await page.goto('/system');
  await expect(page.getByRole('row').filter({ hasText: 'media-lxc' })).toContainText('Update available');
  await expect(page.getByRole('button', { name: 'At target version' })).toBeDisabled();
  await expect(page.getByText('Updates use this pinned target', { exact: false })).toBeVisible();
});

test('manager allows and blocks sensitive updates without changing agent files', async ({ page }) => {
  let allowed = false;
  let failSave = false;
  const dataService = () => ({ ...container, sensitive: true, sensitive_updates_allowed: allowed });
  await page.route('**/api/v1/**', async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path === `/api/v1/containers/${container.id}`) return route.fulfill({ json: dataService() });
    if (path === `/api/v1/containers/${container.id}/preflight`)
      return route.fulfill({
        json: {
          ...preflight,
          can_update: allowed,
          can_dry_run: allowed,
          checks: [
            {
              key: 'sensitive',
              label: 'Data service permission',
              status: allowed ? 'warn' : 'block',
              message: allowed ? 'Updates allowed' : 'Enable updates in Management policy'
            }
          ]
        }
      });
    if (path.endsWith('/allow-sensitive') || path.endsWith('/block-sensitive')) {
      if (failSave) return route.fulfill({ status: 500, json: { error: 'Could not save policy' } });
      allowed = path.endsWith('/allow-sensitive');
      return route.fulfill({ json: dataService() });
    }
    if (path === '/api/v1/containers') return route.fulfill({ json: [dataService()] });
    return route.fallback();
  });
  await page.goto(`/containers/${container.id}`);
  const toggle = page.getByRole('switch', { name: 'Allow updates for this data service' });
  const update = page.getByRole('button', { name: 'Update now', exact: true });
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await expect(page.locator('.stat').filter({ hasText: 'Policy' })).toContainText('Blocked');
  await expect(update).toBeDisabled();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'true');
  await expect(page.locator('.stat').filter({ hasText: 'Policy' })).toContainText('Managed');
  await expect(update).toBeEnabled();
  await page.reload();
  await expect(toggle).toHaveAttribute('aria-checked', 'true');
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await expect(update).toBeDisabled();
  failSave = true;
  await toggle.click();
  await expect(page.getByText('Could not save policy', { exact: true })).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-checked', 'false');
  await expect(update).toBeDisabled();
  await page.goto('/containers');
  await expect(page.getByText('Updates blocked', { exact: true })).toBeVisible();
  allowed = true;
  await page.reload();
  await expect(page.getByText('Updates allowed', { exact: true })).toBeVisible();
});

test('compatibility is independent of release freshness and offers recovery', async ({ page }) => {
  await page.route('**/api/v1/system', (route) =>
    route.fulfill({
      json: {
        version: '0.4.0',
        target_version: 'latest',
        release: { version: '0.4.0', tag: 'control-v0.4.0', checked_at: new Date().toISOString() },
        agent_release: { version: '0.3.12', tag: 'agent-v0.3.12', checked_at: new Date().toISOString() },
        agents: [
          {
            ...agent,
            version: '0.3.10',
            compatibility: {
              status: 'compatible',
              reason: 'Agent protocol matches the server contract (v1).'
            }
          },
          {
            ...agent,
            id: 'old',
            name: 'old-protocol',
            version: '0.3.9',
            compatibility: {
              status: 'incompatible',
              reason: 'Agent protocol is too old. Agent update required; use self-update below.'
            }
          },
          { ...agent, id: 'unknown', name: 'unknown-protocol', version: '0.3.12' }
        ]
      }
    })
  );
  await page.goto('/system');
  const compatible = page.getByRole('row').filter({ hasText: 'media-lxc' });
  await expect(compatible).toContainText('compatible');
  await expect(compatible).toContainText('Update available');
  const incompatible = page.getByRole('row').filter({ hasText: 'old-protocol' });
  await expect(incompatible).toContainText('Agent update required');
  await expect(incompatible.getByRole('button', { name: 'Update to 0.3.12' })).toBeEnabled();
  const unknown = page.getByRole('row').filter({ hasText: 'unknown-protocol' });
  await expect(unknown).toContainText('Up to date');
  await expect(unknown).toContainText('Compatibility has not been verified');
});

test('inventory prioritizes host names and image status, with host search and filtering', async ({
  page
}) => {
  const backup = { ...agent, id: 'lxc-5', name: 'Backups' };
  await page.route('**/api/v1/agents', (route) => route.fulfill({ json: [agent, backup] }));
  await page.route('**/api/v1/containers', (route) =>
    route.fulfill({
      json: [
        container,
        { ...container, id: 'lxc-5:def', agent_id: backup.id, name: 'restic', compose_project: 'backups' }
      ]
    })
  );
  await page.goto('/containers');
  const media = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'immich-server' }) });
  const restic = page.getByRole('row').filter({ has: page.getByRole('link', { name: 'restic' }) });
  await expect(media.getByRole('link', { name: agent.name })).toHaveAttribute('href', `/agents/${agent.id}`);
  await expect(media).toContainText('Update available');
  await expect(media).not.toContainText('sha256:');
  await expect(restic.getByRole('link', { name: backup.name })).toBeVisible();
  await expect(restic).not.toContainText(backup.id);

  const hostFilter = page.getByRole('combobox', { name: 'Filter by host' });
  await hostFilter.selectOption({ label: 'Backups' });
  await expect(media).toHaveCount(0);
  await expect(restic).toBeVisible();
  await hostFilter.selectOption('');
  const search = page.getByRole('textbox', { name: 'Search inventory' });
  await search.fill(' MEDIA-LXC ');
  await expect(media).toBeVisible();
  await expect(restic).toHaveCount(0);
  await search.fill(backup.id);
  await expect(restic).toBeVisible();

  await hostFilter.selectOption({ label: 'media-lxc' });
  await search.clear();
  await page.getByRole('button', { name: 'Select updates in view' }).click();
  await page.getByRole('button', { name: 'Review selected (1)' }).click();
  const review = page
    .getByRole('table')
    .filter({ has: page.getByRole('columnheader', { name: 'Host / scope' }) });
  await expect(review.getByText(agent.name, { exact: true })).toBeVisible();
  await expect(review.getByText('restic', { exact: true })).toHaveCount(0);
});

test('workload details keep the raw agent ID in troubleshooting', async ({ page }) => {
  await page.goto(`/containers/${container.id}`);
  await expect(page.getByRole('link', { name: agent.name })).toBeVisible();
  const rawID = page.getByText(agent.id, { exact: true });
  await expect(rawID).toBeHidden();
  await page.getByText('Troubleshooting details', { exact: true }).click();
  await expect(rawID).toBeVisible();
});

test('inventory remains available when host names cannot be loaded', async ({ page }) => {
  await page.route('**/api/v1/agents', (route) => route.fulfill({ status: 503 }));
  await page.goto('/containers');
  await expect(page.getByRole('link', { name: container.name })).toBeVisible();
  await expect(page.getByRole('link', { name: agent.id })).toHaveAttribute('href', `/agents/${agent.id}`);
  await expect(page.getByRole('button', { name: 'Review all updates (1)' })).toBeEnabled();
});

test('mobile navigation stays readable and can reach every main screen', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 900 });
  await page.goto('/');
  const nav = page.getByRole('navigation', { name: 'Main navigation' });
  for (const name of ['Overview', 'Agents', 'Inventory', 'Activity', 'System']) {
    const link = nav.getByRole('link', { name, exact: true });
    await expect(link).toHaveCSS('font-size', '12px');
    await link.click();
    await expect(link).toHaveAttribute('aria-current', 'page');
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
  }
});

test('overview leads with image updates and links to a filtered inventory', async ({ page }) => {
  await page.route('**/api/v1/containers', (route) =>
    route.fulfill({
      json: [container, { ...container, id: 'second', name: 'already-current', update_available: false }]
    })
  );
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Fleet signals' })).toBeVisible();
  const headings = await page.getByRole('heading', { level: 2 }).allTextContents();
  expect(headings.indexOf('Workloads with image updates')).toBeLessThan(headings.indexOf('Fleet signals'));
  await page.getByRole('link', { name: 'View all updates' }).click();
  await expect(page.getByRole('combobox', { name: 'Filter by status or policy' })).toHaveValue('updates');
  await expect(page.getByRole('link', { name: container.name })).toBeVisible();
  await expect(page.getByRole('link', { name: 'already-current' })).toHaveCount(0);
});

test('activity shows recognizable targets and filters by outcomes and action', async ({ page }) => {
  const jobs = [
    {
      id: 'job-1',
      agent_id: agent.id,
      container_id: container.id,
      target_key: 'f'.repeat(64),
      action: 'update',
      status: 'failed'
    },
    {
      id: 'job-2',
      agent_id: agent.id,
      target_key: `${agent.id}:self-update`,
      action: 'self-update',
      status: 'succeeded'
    }
  ].map((job) => ({ ...job, created_at: new Date().toISOString(), requested_by: 'operator' }));
  await page.route('**/api/v1/jobs?*', (route) => route.fulfill({ json: jobs }));
  await page.goto('/jobs');
  const update = page.getByRole('link', { name: container.name });
  const selfUpdate = page.getByRole('link', { name: agent.name });
  await expect(update).toHaveAttribute('href', '/jobs/job-1');
  await expect(selfUpdate).toHaveAttribute('href', '/jobs/job-2');
  await page.getByRole('combobox', { name: 'Filter activity by status' }).selectOption('failed');
  await expect(update).toBeVisible();
  await expect(selfUpdate).toHaveCount(0);
  await page.getByRole('combobox', { name: 'Filter activity by action' }).selectOption('self-update');
  await expect(page.getByText('No jobs match these filters.')).toBeVisible();
  await page.getByRole('combobox', { name: 'Filter activity by status' }).selectOption('');
  await page.getByRole('textbox', { name: 'Search activity' }).fill('job-2');
  await expect(selfUpdate).toBeVisible();
});

test('agents can be filtered by attention and searched by internal ID', async ({ page }) => {
  await page.route('**/api/v1/agents', (route) =>
    route.fulfill({ json: [agent, { ...agent, id: 'lxc-5', name: 'Backups', read_only: true }] })
  );
  await page.goto('/agents');
  await page.getByRole('combobox', { name: 'Filter agents' }).selectOption('attention');
  await expect(page.getByRole('link', { name: 'Backups' })).toBeVisible();
  await expect(page.getByRole('link', { name: agent.name })).toHaveCount(0);
  await page.getByRole('textbox', { name: 'Search agents' }).fill('lxc-5');
  await expect(page.getByRole('link', { name: 'Backups' })).toBeVisible();
});
