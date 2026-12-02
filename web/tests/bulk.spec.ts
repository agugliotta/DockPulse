import { expect, test, type Page } from '@playwright/test';

const containers = ['first', 'second', 'third', 'protected', 'replica'].map((name, index) => ({
  id: name,
  name,
  agent_id: name === 'third' ? 'other-host' : 'media',
  docker_id: name,
  image: `example/${name}:latest`,
  tag: 'latest',
  current_digest: 'sha256:old',
  remote_digest: 'sha256:new',
  update_available: true,
  runtime_status: 'running',
  management_kind: index === 2 ? 'docker-run' : 'compose',
  compose_project: 'media',
  compose_service: name === 'replica' ? 'first' : name,
  compose_working_dir: '/opt/media',
  labels: {},
  ignored: false,
  protected: name === 'protected',
  sensitive: false,
  manageable: true,
  last_sync: new Date().toISOString()
}));

async function mockBatch(page: Page) {
  const state = {
    updates: [] as string[],
    jobStatus: 'running',
    blocked: false,
    offline: false,
    failDispatch: false,
    dispatchStatus: 502,
    failPoll: false
  };
  await page.route('**/api/v1/**', async (route) => {
    const path = decodeURIComponent(new URL(route.request().url()).pathname);
    if (path.endsWith('/health')) return route.fulfill({ json: { status: 'ok', version: 'test' } });
    if (path === '/api/v1/containers') return route.fulfill({ json: containers });
    const c = containers.find((c) => path.startsWith(`/api/v1/containers/${c.id}`));
    if (c && path.endsWith('/preflight')) {
      const offline = state.offline && c.agent_id === 'media';
      const blocked = c.protected || offline || (state.blocked && c.id === 'first');
      return route.fulfill({
        json: {
          can_update: !blocked,
          checks: blocked
            ? [
                {
                  key: offline ? 'agent_status' : 'protected',
                  status: 'block',
                  message: offline ? 'Agent offline.' : 'Protected by policy.'
                }
              ]
            : []
        }
      });
    }
    if (c && path.endsWith('/update')) {
      expect(route.request().postDataJSON()).toEqual({
        scope: c.management_kind === 'compose' ? 'service' : 'container',
        confirm: true
      });
      state.updates.push(c.id);
      if (state.failDispatch && c.id === 'first')
        return route.fulfill({
          status: state.dispatchStatus,
          json: { error: 'Dispatch rejected or unknown' }
        });
      return route.fulfill({ status: 202, json: { id: `job-${c.id}`, status: 'running' } });
    }
    if (c) return route.fulfill({ json: c });
    if (path === '/api/v1/jobs/job-first' && state.failPoll)
      return route.fulfill({ status: 404, json: { error: 'Job unavailable' } });
    if (path.startsWith('/api/v1/jobs/job-'))
      return route.fulfill({
        json: {
          id: path.split('/').at(-1),
          status: state.jobStatus,
          error: state.jobStatus === 'failed' ? 'Pull failed' : ''
        }
      });
    return route.fulfill({ status: 404, json: { error: `Unexpected ${path}` } });
  });
  await page.goto('/containers');
  return state;
}

test('batch reviews exclusions and replicas, continues after a confirmed failure and retries only failed targets', async ({
  page
}) => {
  const state = await mockBatch(page);
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  const batch = page.getByRole('region', { name: 'Batch updates' });
  await expect(batch.getByText('3 updates ready · 2 excluded')).toBeVisible();
  await expect(batch.getByText('Protected by policy.')).toBeVisible();
  await expect(batch.getByText('Included through another replica of this Compose service.')).toBeVisible();
  expect(state.updates).toEqual([]);
  await batch.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect.poll(() => state.updates).toEqual(['first']);
  await expect(batch.getByRole('link', { name: 'View job' })).toHaveCount(1);
  state.jobStatus = 'failed';
  await expect.poll(() => state.updates).toEqual(['first', 'second']);
  state.jobStatus = 'succeeded';
  await expect(batch.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['first', 'second', 'third']);
  await expect(batch.getByText('2 updated · 1 failed · 0 pending')).toBeVisible();
  await batch.getByRole('button', { name: 'Review failed updates (1)' }).click();
  expect(state.updates).toEqual(['first', 'second', 'third']);
  await batch.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(batch.getByText('3 updated · 0 failed · 0 pending')).toBeVisible();
  expect(state.updates).toEqual(['first', 'second', 'third', 'first']);
});

test('batch selection scopes the update and revalidates policies after confirmation', async ({ page }) => {
  const state = await mockBatch(page);
  await page.getByRole('checkbox', { name: 'Select first', exact: true }).check();
  await page.getByRole('button', { name: 'Review selected (1)' }).click();
  await expect(page.getByRole('button', { name: 'Confirm 1 updates' })).toBeEnabled();
  state.blocked = true;
  await page.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(page.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual([]);
});

test('stop waits for the current job and prevents any subsequent update', async ({ page }) => {
  const state = await mockBatch(page);
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect.poll(() => state.updates).toEqual(['first']);
  await page.getByRole('button', { name: 'Stop after current update', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Stopping after current update…' })).toBeDisabled();
  state.jobStatus = 'succeeded';
  await expect(
    page.getByText('Batch stopped. Review the results before starting another batch.')
  ).toBeVisible();
  expect(state.updates).toEqual(['first']);
});

test('uncertain dispatch pauses the affected agent and continues other hosts', async ({ page }) => {
  const state = await mockBatch(page);
  state.failDispatch = true;
  state.jobStatus = 'succeeded';
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['first', 'third']);
  await expect(page.getByText('1 updated · 0 failed · 2 pending')).toBeVisible();
  await expect(page.getByRole('button', { name: /Review failed updates/ })).toHaveCount(0);
});

test('explicit dispatch rejection continues to the next target on the same agent', async ({ page }) => {
  const state = await mockBatch(page);
  state.failDispatch = true;
  state.dispatchStatus = 409;
  state.jobStatus = 'succeeded';
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['first', 'second', 'third']);
  await expect(page.getByText('2 updated · 1 failed · 0 pending')).toBeVisible();
});

test('lost job tracking pauses its agent even when polling returns 404', async ({ page }) => {
  const state = await mockBatch(page);
  state.failPoll = true;
  state.jobStatus = 'succeeded';
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['first', 'third']);
  await expect(page.getByText('1 updated · 0 failed · 2 pending')).toBeVisible();
});

test('agent going offline after review pauses its targets and continues other hosts', async ({ page }) => {
  const state = await mockBatch(page);
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await expect(page.getByRole('button', { name: 'Confirm 3 updates' })).toBeEnabled();
  state.offline = true;
  state.jobStatus = 'succeeded';
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['third']);
  await expect(page.getByText('1 updated · 0 failed · 2 pending')).toBeVisible();
});

test('standalone selection completes and review fits mobile and desktop', async ({ page }, testInfo) => {
  const state = await mockBatch(page);
  await page.getByRole('checkbox', { name: 'Select third', exact: true }).check();
  await page.getByRole('button', { name: 'Review selected (1)' }).click();
  const batch = page.getByRole('region', { name: 'Batch updates' });
  await expect(batch.getByRole('button', { name: 'Confirm 1 updates' })).toBeEnabled();
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    await expect(batch).toBeVisible();
    await page.screenshot({ path: testInfo.outputPath(`batch-${width}.png`), fullPage: true });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
  }
  state.jobStatus = 'succeeded';
  await batch.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(batch.getByText('Batch finished.', { exact: true })).toBeVisible();
  expect(state.updates).toEqual(['third']);
  await expect(batch.getByRole('link', { name: 'View job' })).toHaveAttribute('href', '/jobs/job-third');
});
