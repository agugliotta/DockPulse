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
function savedBatch() {
  return {
    id: 'batch_saved',
    status: 'running',
    stop_requested: false,
    requested_by: 'test',
    created_at: new Date().toISOString(),
    entries: containers.slice(0, 3).map((c, i) => ({
      container_id: c.id,
      name: c.name,
      agent_id: c.agent_id,
      scope: i === 2 ? 'container' : 'service',
      status: i === 0 ? 'running' : 'pending',
      message: '',
      job_id: i === 0 ? 'job-first' : ''
    }))
  };
}
async function mockBatch(page: Page) {
  const state = {
    batch: null as ReturnType<typeof savedBatch> | null,
    posts: [] as { request_id: string; container_ids: string[]; confirm: boolean }[],
    loseResponse: false,
    failPoll: false
  };
  await page.route('**/api/v1/**', async (route) => {
    const path = decodeURIComponent(new URL(route.request().url()).pathname);
    if (path.endsWith('/health')) return route.fulfill({ json: { status: 'ok', version: 'test' } });
    if (path === '/api/v1/agents')
      return route.fulfill({
        json: [
          { id: 'media', name: 'Media' },
          { id: 'other-host', name: 'Backups' }
        ]
      });
    if (path === '/api/v1/containers') return route.fulfill({ json: containers });
    if (path === '/api/v1/batches' && route.request().method() === 'POST') {
      const body = route.request().postDataJSON();
      state.posts.push(body);
      if (!state.batch || state.batch.status !== 'running') {
        const id = state.batch ? 'batch_retry' : 'batch_saved';
        state.batch = {
          ...savedBatch(),
          id,
          entries: savedBatch().entries.filter((e) => body.container_ids.includes(e.container_id))
        };
      }
      if (state.loseResponse) {
        state.loseResponse = false;
        return route.abort();
      }
      return route.fulfill({ status: 202, json: state.batch });
    }
    if (path === '/api/v1/batches') return route.fulfill({ json: state.batch ? [state.batch] : [] });
    if (path.endsWith('/stop')) {
      if (state.batch) state.batch.stop_requested = true;
      return route.fulfill({ json: state.batch });
    }
    if (path === '/api/v1/batches/batch_saved' || path === '/api/v1/batches/batch_retry')
      return state.failPoll
        ? route.fulfill({ status: 503, json: { error: 'Connection interrupted' } })
        : route.fulfill({ json: state.batch });
    if (path === '/api/v1/jobs') return route.fulfill({ json: [] });
    if (path.endsWith('/logs')) return route.fulfill({ json: [] });
    if (path === '/api/v1/jobs/job-first')
      return route.fulfill({
        json: {
          id: 'job-first',
          status: 'succeeded',
          action: 'update',
          correlation_id: 'batch_saved',
          target_key: 'first',
          created_at: new Date().toISOString()
        }
      });
    const c = containers.find((c) => path.startsWith(`/api/v1/containers/${c.id}`));
    if (c && path.endsWith('/preflight'))
      return route.fulfill({
        json: {
          can_update: !c.protected,
          checks: c.protected ? [{ status: 'block', message: 'Protected by policy.' }] : []
        }
      });
    if (c && route.request().method() === 'GET') return route.fulfill({ json: c });
    throw new Error(`Unexpected request: ${route.request().method()} ${path}`);
  });
  return state;
}

test('review excludes blocked replicas and submits one durable batch only after confirmation', async ({
  page
}) => {
  const state = await mockBatch(page);
  await page.goto('/containers');
  await page.getByRole('button', { name: 'Review all updates (5)' }).click();
  await expect(page.getByText('3 updates ready · 2 excluded')).toBeVisible();
  await expect(page.getByText('Protected by policy.')).toBeVisible();
  expect(state.posts).toHaveLength(0);
  await page.getByRole('button', { name: 'Confirm 3 updates' }).click();
  await expect(page).toHaveURL(/\/batches\/batch_saved$/);
  expect(state.posts).toHaveLength(1);
  expect(state.posts[0]).toMatchObject({ confirm: true, container_ids: ['first', 'second', 'third'] });
  expect(state.posts[0].request_id).toHaveLength(32);
});

test('job navigation, back, reload and Activity retain progress without dispatching again', async ({
  page
}) => {
  const state = await mockBatch(page);
  state.batch = savedBatch();
  await page.goto('/batches/batch_saved');
  await expect(page.getByText('0 updated · 0 failed · 3 pending · 0 skipped')).toBeVisible();
  await page.getByRole('link', { name: 'View job', exact: true }).click();
  await expect(page).toHaveURL(/\/jobs\/job-first$/);
  state.batch.entries[0].status = 'succeeded';
  state.batch.entries[1].status = 'running';
  await page.getByRole('link', { name: 'Back to batch progress' }).click();
  await expect(page.getByText('1 updated · 0 failed · 2 pending · 0 skipped')).toBeVisible();
  await page.reload();
  await expect(page.getByText('1 updated · 0 failed · 2 pending · 0 skipped')).toBeVisible();
  await page.getByRole('link', { name: 'Activity', exact: true }).last().click();
  await page.getByRole('link', { name: 'View batch · 3 workloads' }).click();
  await expect(page.getByRole('heading', { name: 'Batch progress' })).toBeVisible();
  expect(state.posts).toHaveLength(0);
});

test('lost creation response retries the same idempotency key', async ({ page }) => {
  const state = await mockBatch(page);
  state.loseResponse = true;
  await page.goto('/containers');
  await page.getByRole('checkbox', { name: 'Select third', exact: true }).check();
  await page.getByRole('button', { name: 'Review selected (1)' }).click();
  await page.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(page.getByRole('alert')).toContainText('Check saved batches');
  await page.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(page).toHaveURL(/\/batches\/batch_saved$/);
  expect(state.posts).toHaveLength(2);
  expect(state.posts[0]).toEqual(state.posts[1]);
  expect(state.posts[0].container_ids).toEqual(['third']);
});

test('stop is saved on the server and remains visible after reload', async ({ page }) => {
  const state = await mockBatch(page);
  state.batch = savedBatch();
  await page.goto('/batches/batch_saved');
  await page.getByRole('button', { name: 'Stop after current update', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Stopping after current update…' })).toBeDisabled();
  await page.reload();
  await expect(page.getByRole('button', { name: 'Stopping after current update…' })).toBeDisabled();
  expect(state.posts).toHaveLength(0);
});

test('retries re-review confirmed failures excluding paused agents', async ({ page }) => {
  const state = await mockBatch(page);
  state.batch = savedBatch();
  state.batch.status = 'finished';
  state.batch.entries[0].status = 'failed';
  state.batch.entries[1].status = 'unknown';
  state.batch.entries[2].status = 'failed';
  await page.goto('/batches/batch_saved');
  await page.getByRole('button', { name: 'Review failed updates (1)' }).click();
  const review = page.getByRole('region', { name: 'Batch updates' });
  await expect(review.getByText('third', { exact: true })).toBeVisible();
  await expect(review.getByRole('button', { name: 'Confirm 1 updates' })).toBeEnabled();
  expect(state.posts).toHaveLength(0);
  await review.getByRole('button', { name: 'Confirm 1 updates' }).click();
  await expect(page).toHaveURL(/\/batches\/batch_retry$/);
  await expect(page.getByRole('heading', { name: 'Review updates' })).toHaveCount(0);
  await expect(page.getByText('1 workloads · running')).toBeVisible();
  expect(state.posts[0].container_ids).toEqual(['third']);
});

test('polling failure preserves last progress and recovers without mutations', async ({ page }) => {
  const state = await mockBatch(page);
  state.batch = savedBatch();
  await page.goto('/batches/batch_saved');
  await expect(page.getByText('0 updated · 0 failed · 3 pending · 0 skipped')).toBeVisible();
  state.failPoll = true;
  await expect(page.getByRole('alert')).toContainText('server continues independently');
  await expect(page.getByText('0 updated · 0 failed · 3 pending · 0 skipped')).toBeVisible();
  state.failPoll = false;
  state.batch.entries[0].status = 'succeeded';
  await expect(page.getByText('1 updated · 0 failed · 2 pending · 0 skipped')).toBeVisible();
  expect(state.posts).toHaveLength(0);
});

test('saved progress fits mobile and desktop', async ({ page }, testInfo) => {
  const state = await mockBatch(page);
  state.batch = savedBatch();
  await page.goto('/batches/batch_saved');
  await expect(page.getByRole('heading', { name: 'Batch progress' })).toBeVisible();
  await expect(page.getByText('Backups', { exact: true })).toBeVisible();
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 1000 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await page.screenshot({ path: testInfo.outputPath(`batch-${width}.png`), fullPage: true });
  }
});
