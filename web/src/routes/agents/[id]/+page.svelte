<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { api, since, type Agent, type Container } from '#lib/api.ts';
  import Status from '#lib/Status.svelte';
  import PolicyStatus from '#lib/PolicyStatus.svelte';
  import ImageStatus from '#lib/ImageStatus.svelte';
  let agent = $state<Agent | null>(null);
  let containers = $state<Container[]>([]);
  let loading = $state(true);
  let error = $state('');
  async function load() {
    loading = true;
    try {
      [agent, containers] = await Promise.all([
        api<Agent>(`/agents/${page.params.id}`),
        api<Container[]>(`/agents/${page.params.id}/containers`)
      ]);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  async function refresh() {
    loading = true;
    try {
      await api(`/agents/${page.params.id}/refresh`, { method: 'POST', body: '{}' });
      await load();
    } catch (e) {
      error = (e as Error).message;
      loading = false;
    }
  }
  onMount(load);
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <a class="back-link" href="/agents">← All agents</a>
  {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}
  {#if agent}<header class="page-head">
      <div>
        <span class="eyebrow">Agent detail</span>
        <h1>{agent.name || agent.id}</h1>
        <p>Docker workloads and update status for this host.</p>
      </div>
      <div class="actions">
        <Status value={agent.status} /><button
          class="btn primary"
          disabled={loading || agent.status === 'offline'}
          onclick={refresh}
        >
          {loading ? 'Refreshing…' : 'Refresh inventory'}
        </button>
      </div>
    </header>
    <div class="grid stats">
      <div class="stat">
        <span class="label">Workloads</span><strong>{containers.length}</strong><small>
          {containers.filter((c) => c.runtime_status === 'running').length} currently running
        </small>
      </div>
      <div class="stat attn">
        <span class="label">Updates</span><strong>
          {containers.filter((c) => c.update_available).length}
        </strong><small>Images that differ from the registry</small>
      </div>
      <div class="stat">
        <span class="label">Heartbeat</span><strong style="font-size:20px">
          {since(agent.last_heartbeat)}
        </strong><small>{agent.status}</small>
      </div>
      <div class="stat">
        <span class="label">Execution</span><strong style="font-size:20px">
          {agent.read_only ? 'Read only' : 'Enabled'}
        </strong><small>
          {agent.read_only ? 'Updates blocked on this host' : 'This host accepts updates'}
        </small>
      </div>
    </div>
    <section class="panel">
      <div class="panel-head">
        <h2>Local inventory</h2>
        <span>synced {since(agent.last_sync)}</span>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Container</th><th>Runtime</th><th>Deployment</th><th>Image status</th><th>Update policy</th>
            </tr>
          </thead><tbody>
            {#each containers as c (c.id)}<tr>
                <td>
                  <a class="name" href={`/containers/${encodeURIComponent(c.id)}`}>{c.name}</a><span
                    class="sub"
                  >
                    {c.image}
                  </span>
                </td><td><Status value={c.runtime_status} /></td><td>
                  {c.management_kind === 'compose' ? 'Compose' : 'Standalone'}{#if c.compose_project}<span
                      class="sub"
                    >
                      {c.compose_project}
                    </span>{/if}
                </td><td><ImageStatus container={c} /></td><td><PolicyStatus container={c} /></td>
              </tr>{:else}<tr>
                <td colspan="5" class="empty">This agent has not reported any workloads.</td>
              </tr>{/each}
          </tbody>
        </table>
      </div>
    </section>
    <details class="panel tech-fold spaced-panel">
      <summary>Agent connection details</summary>
      <dl class="detail-list">
        <dt>Agent ID</dt>
        <dd><code>{agent.id}</code></dd>
        <dt>Address</dt>
        <dd><code>{agent.base_url}</code></dd>
        <dt>Installed version</dt>
        <dd>{agent.version || 'Unknown'}</dd>
      </dl>
    </details>
  {:else if loading}<p class="empty">Loading agent…</p>{/if}
</section>
