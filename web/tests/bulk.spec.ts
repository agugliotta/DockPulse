import { expect, test, type Page } from '@playwright/test';

const containers = ['first', 'second', 'third', 'protected', 'replica'].map((name, index) => ({
  id: name,
  name,
  agent_id: 'media',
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
  const state = { updates: [] as string[], jobStatus: 'running', blocked: false, failDispatch: false };
  await page.route('**/api/v1/**', async (route) => {
    const path = decodeURIComponent(new URL(route.request().url()).pathname);
    if (path.endsWith('/health')) return route.fulfill({ json: { status: 'ok', version: 'test' } });
    if (path === '/api/v1/containers') return route.fulfill({ json: containers });
    const c = containers.find((c) => path.startsWith(`/api/v1/containers/${c.id}`));
    if (c && path.endsWith('/preflight')) {
      const blocked = c.protected || (state.blocked && c.id === 'first');
      return route.fulfill({
        json: {
          can_update: !blocked,
          checks: blocked ? [{ status: 'block', message: 'Protected by policy.' }] : []
        }
      });
    }
    if (c && path.endsWith('/update')) {
      expect(route.request().postDataJSON()).toEqual({
        scope: c.management_kind === 'compose' ? 'service' : 'container',
        confirm: true
      });
      state.updates.push(c.id);
      if (state.failDispatch) return route.fulfill({ status: 502, json: { error: 'Acceptance unknown' } });
      return route.fulfill({ status: 202, json: { id: `job-${c.id}`, status: 'running' } });
    }
    if (c) return route.fulfill({ json: c });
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

test('batch reviews exclusions and replicas, confirms and dispatches sequentially, stopping on failure', async ({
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
  state.jobStatus = 'succeeded';
  await expect.poll(() => state.updates).toEqual(['first', 'second']);
  state.jobStatus = 'failed';
  await expect(
    batch.getByText('Batch stopped. Review the results before starting another batch.')
  ).toBeVisible();
  expect(state.updates).toEqual(['first', 'second']);
  await expect(batch.getByText('Batch stopped before this update started.')).toBeVisible();
});

test('batch selection scopes the update and revalidates policies after confirmation', async ({ page }) => {
  const state = await mockBatch(page);
  await page.getByRole('checkbox', { name: 'Select first', exact: true }).check();
  await page.getByRole('button', { name: 'Review selected (1)' }).click();
  await expect(page.getByRole('button', { name: 'Confirm 1 updates' })).toBeEnabled();
  state.blocked = true;
  await page.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(
    page.getByText('Batch stopped. Review the results before starting another batch.')
  ).toBeVisible();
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

test('uncertain dispatch stops the batch without retrying the mutation', async ({ page }) => {
  const state = await mockBatch(page);
  state.failDispatch = true;
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page.getByText('Acceptance unknown', { exact: false })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Done', exact: true })).toBeVisible();
  expect(state.updates).toEqual(['first']);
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
