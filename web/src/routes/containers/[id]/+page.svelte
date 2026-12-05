<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import {
    api,
    parsePlan,
    since,
    type Agent,
    type Container,
    type Job,
    type UpdatePreflight
  } from '#lib/api.ts';
  import { agentLink, hostName, loadHostDirectory } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';
  import ImageStatus from '#lib/ImageStatus.svelte';
  import { allowsSensitiveUpdates } from '#lib/api.ts';
  let hosts = $state<ReadonlyMap<string, Agent>>(new Map());
  let item = $state<Container | null>(null);
  let preflight = $state<UpdatePreflight | null>(null);
  let loading = $state(true);
  let error = $state('');
  let scope = $state('service');
  let dryRunPlan = $state<ReturnType<typeof parsePlan>>(null);
  let dryRunText = $state('');
  let dryRunScope = $state('');
  let dryRunOpen = $state(false);
  const previewSeen = $derived(Boolean((dryRunPlan || dryRunText) && dryRunScope === scope));
  const policyBlocked = $derived(
    Boolean(item && (item.ignored || item.protected || (item.sensitive && !allowsSensitiveUpdates(item))))
  );
  const updateReady = $derived(!loading && Boolean(preflight?.can_update));
  const blockers = $derived(preflight?.checks.filter((check) => check.status === 'block') ?? []);
  const updateState = $derived(
    !preflight ? 'loading' : !preflight.can_update ? 'preflight-blocked' : 'ready'
  );
  const updateHint = $derived(
    updateState === 'ready'
      ? 'Preflight passed. Update is ready for the selected scope.'
      : !preflight
        ? 'Checking whether this workload can be updated.'
        : blockers.length
          ? blockers[0].message
          : 'Preflight still blocks this update.'
  );
  const previewHint = $derived(
    previewSeen
      ? 'Preview is advisory. Runtime conditions can still change before the update runs.'
      : 'Preview is optional and makes no Docker changes.'
  );
  async function load() {
    loading = true;
    try {
      const loaded = await api<Container>(`/containers/${page.params.id}`);
      item = loaded;
      scope = loaded.management_kind === 'compose' ? 'service' : 'container';
      dryRunPlan = null;
      dryRunText = '';
      dryRunScope = '';
      dryRunOpen = false;
      await loadPreflight(scope);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  async function loadPreflight(nextScope = scope) {
    preflight = await api<UpdatePreflight>(
      `/containers/${page.params.id}/preflight?scope=${encodeURIComponent(nextScope)}`
    );
  }
  async function changeScope(nextScope: string) {
    scope = nextScope;
    preflight = null;
    dryRunPlan = null;
    dryRunText = '';
    dryRunScope = '';
    dryRunOpen = false;
    error = '';
    try {
      await loadPreflight(nextScope);
    } catch (e) {
      error = (e as Error).message;
    }
  }
  async function flag(action: string) {
    loading = true;
    error = '';
    preflight = null;
    dryRunPlan = null;
    dryRunText = '';
    dryRunScope = '';
    dryRunOpen = false;
    try {
      item = await api<Container>(`/containers/${page.params.id}/${action}`, { method: 'POST', body: '{}' });
      await loadPreflight(scope);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  async function flagStack(action: string) {
    if (!item?.compose_project) return;
    loading = true;
    try {
      await api(`/stacks/${item.agent_id}/${encodeURIComponent(item.compose_project)}/${action}`, {
        method: 'POST',
        body: '{}'
      });
      await load();
    } catch (e) {
      error = (e as Error).message;
      loading = false;
    }
  }
  async function dry() {
    loading = true;
    error = '';
    try {
      const j = await api<Job>(`/containers/${page.params.id}/dry-run`, {
        method: 'POST',
        body: JSON.stringify({ scope })
      });
      dryRunText = j.dry_run_plan || 'Plan accepted';
      dryRunPlan = parsePlan(j.dry_run_plan);
      dryRunScope = scope;
      dryRunOpen = true;
      await loadPreflight(scope);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  async function update() {
    if (!updateReady) {
      return;
    }
    loading = true;
    error = '';
    try {
      const j = await api<Job>(`/containers/${page.params.id}/update`, {
        method: 'POST',
        body: JSON.stringify({ scope, confirm: true })
      });
      await goto(`/jobs/${j.id}`);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  onMount(() => {
    void load();
    void loadHostDirectory().then((directory) => {
      hosts = directory;
    });
  });
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <a class="back-link" href="/containers">← Inventory</a>
  {#if item}<header class="page-head">
      <div>
        <span class="eyebrow">
          {item.management_kind === 'compose' ? 'Compose service' : 'Standalone workload'}
        </span>
        <h1>{item.name}</h1>
        <p>{item.image} · synced {since(item.last_sync)}</p>
      </div>
      <div class="actions">
        <ImageStatus container={item} />
      </div>
    </header>
    {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}{#if item.safety_reason}<div
        class="callout"
      >
        Policy note: {item.safety_reason}
      </div>{/if}
    <div class="grid stats workload-stats">
      <div class="stat">
        <span class="label">Source</span><strong>
          {item.management_kind === 'compose' ? 'Compose' : 'Container'}
        </strong><small>{item.compose_project || 'Standalone'}</small>
      </div>
      <div class="stat">
        <span class="label">Policy</span><strong>
          {policyBlocked ? 'Blocked' : item.manageable ? 'Managed' : 'Review'}
        </strong><small>
          {policyBlocked
            ? 'Updates blocked · review Management policy'
            : item.manageable
              ? 'Eligible for preview'
              : 'Review workload contract'}
        </small>
      </div>
      <div class="stat">
        <span class="label">Runtime</span><strong>{item.runtime_status}</strong><small>
          Synced {since(item.last_sync)}
        </small>
      </div>
    </div>
    <section class="panel readiness-panel" style="margin-top:16px">
      <div class="panel-head">
        <div>
          <h2>Update readiness</h2>
          <span>Preflight checks, optional preview and the final update action</span>
        </div>
      </div>
      <div class="readiness">
        <div class="readiness-note">
          <div class="callout" role="status">{updateHint}</div>
          {#if policyBlocked}<p>
              <a class="text-link" href="#management-policy">Review management policy</a>
            </p>{/if}
        </div>
        {#if preflight}
          <details class="tech-fold" open={blockers.length > 0}>
            <summary>Preflight checks ({preflight.checks.length})</summary>
            <div class="checklist">
              {#each preflight.checks as check}
                <div class="check {check.status}">
                  <Status value={check.status} label={check.status} />
                  <div><strong>{check.label}</strong><span>{check.message}</span></div>
                </div>
              {/each}
            </div>
          </details>
        {/if}
        <div class="operation-actions">
          {#if item.management_kind === 'compose'}<select
              class="btn"
              value={scope}
              onchange={(e) => changeScope(e.currentTarget.value)}
              aria-label="Update scope"
            >
              <option value="service">This service</option><option value="stack">Entire stack</option>
            </select>{/if}<button
            class="btn"
            disabled={loading || !preflight?.can_dry_run}
            title={!preflight?.can_dry_run
              ? 'Run preflight checks before previewing changes.'
              : 'Optional preview; does not block Update now.'}
            onclick={dry}
          >
            Preview changes
          </button><button class="btn primary" disabled={!updateReady} title={updateHint} onclick={update}>
            Update now
          </button>
          <details class="menu">
            <summary class="btn">More actions</summary>
            <div class="menu-panel">
              <button class="btn" onclick={() => flag(item?.ignored ? 'unignore' : 'ignore')}>
                {item.ignored ? 'Unignore' : 'Ignore'}
              </button>
              <button class="btn" onclick={() => flag(item?.protected ? 'unprotect' : 'protect')}>
                {item.protected ? 'Unprotect' : 'Protect'}
              </button>
              {#if item.management_kind === 'compose'}<button
                  class="btn"
                  onclick={() => flagStack(item?.ignored ? 'unignore' : 'ignore')}
                >
                  {item.ignored ? 'Unignore stack' : 'Ignore stack'}
                </button>{/if}
            </div>
          </details>
        </div>
        <p class="sub">{previewHint}</p>
        {#if dryRunOpen}
          <div class="dry-run-panel">
            <div class="panel-head dry-run-head">
              <div>
                <h3>Preview changes</h3>
                <span>Optional inspection. It does not gate Update now.</span>
              </div>
              <button class="btn" onclick={() => (dryRunOpen = false)}>Hide preview</button>
            </div>
            {#if dryRunPlan}
              <div class="plan">
                <div class="plan-summary">
                  <div>
                    <span>Target</span>
                    <strong>{dryRunPlan.target}</strong>
                  </div>
                  <div>
                    <span>Scope</span>
                    <strong>{dryRunPlan.scope}</strong>
                  </div>
                </div>
                <ol class="plan-steps">
                  {#each dryRunPlan.steps as step}
                    <li>{step}</li>
                  {/each}
                </ol>
                {#if dryRunPlan.warnings?.length}
                  <div class="plan-warnings">
                    {#each dryRunPlan.warnings as warning}
                      <div class="callout">{warning}</div>
                    {/each}
                  </div>
                {/if}
              </div>
            {:else}
              <pre>{dryRunText || 'Preview accepted.'}</pre>
            {/if}
            <div class="dry-run-actions">
              <div class="callout" style="margin:0">
                This snapshot can help you understand the change, but it is not a guarantee that the live
                update will succeed.
              </div>
            </div>
          </div>
        {/if}
      </div>
    </section>
    <div class="detail-grid spaced-panel">
      <section class="panel">
        <div class="panel-head">
          <h2>Image & runtime</h2>
          <span>{item.runtime_status}</span>
        </div>
        <dl class="detail-list">
          <dt>Image reference</dt>
          <dd class="mono">{item.image}</dd>
          <dt>Docker host</dt>
          <dd><a href={agentLink(item.agent_id)}>{hostName(item.agent_id, hosts)}</a></dd>
          <dt>Image comparison</dt>
          <dd>
            {#if !item.current_digest || !item.remote_digest}
              Could not compare the installed image with the registry. Refresh the agent's inventory to retry.
            {:else if item.update_available}
              The registry image differs from the installed image. Review Update readiness below before
              updating.
            {:else}
              The installed image matches the registry image at the last check.
            {/if}
          </dd>
        </dl>
        <details class="tech-fold">
          <summary>Troubleshooting details</summary>
          <p>
            Image fingerprints identify the exact image content used in this comparison. The container ID
            helps locate this container in Docker logs and commands.
          </p>
          <dl class="detail-list">
            <dt>Installed image fingerprint</dt>
            <dd><code>{item.current_digest || 'Unavailable'}</code></dd>
            <dt>Registry image fingerprint</dt>
            <dd><code>{item.remote_digest || 'Not evaluated'}</code></dd>
            <dt>Agent ID</dt>
            <dd><code>{item.agent_id}</code></dd>
            <dt>Container ID</dt>
            <dd><code>{item.docker_id}</code></dd>
          </dl>
        </details>
      </section>
      <section class="panel">
        <div class="panel-head"><h2 id="management-policy">Management policy</h2></div>
        {#if item.sensitive}
          <div class="sensitive-policy">
            <strong>Data service updates</strong>
            <button
              class="btn"
              role="switch"
              aria-label="Allow updates for this data service"
              aria-checked={allowsSensitiveUpdates(item)}
              disabled={loading}
              onclick={() => flag(allowsSensitiveUpdates(item!) ? 'block-sensitive' : 'allow-sensitive')}
            >
              {allowsSensitiveUpdates(item) ? 'Allowed · click to block' : 'Blocked · click to allow'}
            </button>
            <p>Applies only to this service. Allowing updates does not start an update.</p>
          </div>
        {/if}
        <dl class="detail-list">
          <dt>Manageable</dt>
          <dd>{item.manageable ? 'Yes' : 'No'}</dd>
          <dt>Data service</dt>
          <dd>{item.sensitive ? 'Yes · updates require permission' : 'No'}</dd>
          <dt>Ignored</dt>
          <dd>{item.ignored ? 'Yes' : 'No'}</dd>
          <dt>Protected</dt>
          <dd>{item.protected ? 'Yes' : 'No'}</dd>
          <dt>Origin</dt>
          <dd>{item.management_kind}</dd>
          {#if item.compose_project}<dt>Stack</dt>
            <dd>{item.compose_project} / {item.compose_service}</dd>
            <dt>Working dir</dt>
            <dd class="mono">{item.compose_working_dir}</dd>{/if}
        </dl>
      </section>
    </div>
  {:else if error}<div class="callout errorbox" role="alert">{error}</div>
  {:else if loading}<p class="empty">Loading workload…</p>{/if}
</section>

<style>
  .workload-stats {
    grid-template-columns: repeat(auto-fit, minmax(130px, 1fr));
  }
  .page-head p {
    overflow-wrap: anywhere;
  }
  .sensitive-policy {
    padding: 18px;
    border-bottom: 1px solid var(--line);
  }
  .sensitive-policy strong {
    display: block;
    margin-bottom: 10px;
  }
  .sensitive-policy .btn {
    width: 100%;
  }
  .sensitive-policy p {
    margin: 10px 0 0;
    color: var(--muted);
    font-size: 13px;
    line-height: 1.5;
  }
</style>
