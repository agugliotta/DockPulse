<script lang="ts">
  import { page } from '$app/state';
  import { onMount } from 'svelte';
  import { api, allowsSensitiveUpdates, type Agent, type Container } from '#lib/api.ts';
  import { agentLink, hostName, loadHostDirectory } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';
  import PolicyStatus from '#lib/PolicyStatus.svelte';
  import ImageStatus from '#lib/ImageStatus.svelte';
  import BatchList from '#lib/BatchList.svelte';
  import BulkUpdate from '#lib/BulkUpdate.svelte';
  let selected = $state<string[]>([]);
  let batch = $state<Container[] | null>(null);
  let containers = $state<Container[]>([]);
  const available = $derived(containers.filter((c) => c.update_available));
  let hosts = $state<ReadonlyMap<string, Agent>>(new Map());
  let hostFilter = $state('');
  let query = $state('');
  const hostOptions = $derived(
    [...new Set(containers.map((c) => c.agent_id))].sort(
      (a, b) => hostName(a, hosts).localeCompare(hostName(b, hosts)) || a.localeCompare(b)
    )
  );
  let filter = $state('all');
  let loading = $state(true);
  let error = $state('');
  async function load() {
    loading = true;
    error = '';
    selected = [];
    try {
      [containers, hosts] = await Promise.all([api<Container[]>('/containers'), loadHostDirectory()]);
      if (!containers.some((c) => c.agent_id === hostFilter)) hostFilter = '';
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  $effect(() => {
    const value = page.url.searchParams.get('filter');
    filter = value === 'updates' ? value : 'all';
  });
  onMount(load);
  async function closeBatch() {
    batch = null;
    selected = [];
    await load();
  }
  const shown = $derived(
    containers.filter(
      (c) =>
        (!hostFilter || c.agent_id === hostFilter) &&
        (!query.trim() ||
          [c.name, c.image, c.compose_project, c.compose_service, hostName(c.agent_id, hosts), c.agent_id]
            .join(' ')
            .toLowerCase()
            .includes(query.trim().toLowerCase())) &&
        (filter === 'all' ||
          (filter === 'updates' && c.update_available) ||
          (filter === 'protected' && (c.protected || (c.sensitive && !allowsSensitiveUpdates(c)))) ||
          (filter === 'ignored' && c.ignored))
    )
  );
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Fleet inventory</span>
      <h1>Containers</h1>
      <p>Find workloads by host and see which images have updates.</p>
    </div>
    <div class="actions">
      <button class="btn" disabled={loading || batch !== null} onclick={load}>Reload inventory</button>
      <button
        class="btn primary"
        disabled={loading || batch !== null || !available.length}
        onclick={() => {
          batch = [...available];
        }}
      >
        Review all updates ({available.length})
      </button>
    </div>
  </header>
  <BatchList />
  {#if batch}<BulkUpdate targets={batch} {hosts} onclose={closeBatch} />{/if}
  <div class="toolbar">
    <input
      class="search"
      bind:value={query}
      aria-label="Search inventory"
      placeholder="Search workload, host, image or stack…"
    />
    <select class="btn" aria-label="Filter by host" bind:value={hostFilter}>
      <option value="">All hosts</option>
      {#each hostOptions as id (id)}
        {@const name = hostName(id, hosts)}
        <option value={id}>
          {name}{hostOptions.some((other) => other !== id && hostName(other, hosts) === name)
            ? ` (${id})`
            : ''}
        </option>
      {/each}
    </select>
    <select class="btn" aria-label="Filter by status or policy" bind:value={filter}>
      <option value="all">All workloads</option><option value="updates">Updates available</option><option
        value="protected"
      >
        Protected
      </option><option value="ignored">Ignored</option>
    </select>
  </div>
  <div class="actions" style="margin-bottom: 16px">
    <button
      class="btn"
      disabled={loading || batch !== null || !shown.some((c) => c.update_available)}
      onclick={() => {
        selected = shown.filter((c) => c.update_available).map((c) => c.id);
      }}
    >
      Select updates in view
    </button>
    <button
      class="btn"
      disabled={loading || batch !== null || !selected.length}
      onclick={() => {
        selected = [];
      }}
    >
      Clear selection
    </button>
    <button
      class="btn primary"
      disabled={loading || batch !== null || !selected.length}
      onclick={() => {
        batch = containers.filter((c) => selected.includes(c.id));
      }}
    >
      Review selected ({selected.length})
    </button>
  </div>
  {#if error}<div class="callout errorbox">{error}</div>{/if}
  <section class="panel" aria-busy={loading}>
    <div class="panel-head">
      <h2>Inventory</h2>
      <span>{shown.length} of {containers.length}</span>
    </div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr>
            <th>Select</th><th>Workload</th><th>Host</th><th>Runtime</th><th>Image status</th><th>
              Update policy
            </th>
          </tr>
        </thead><tbody>
          {#each shown as c (c.id)}<tr>
              <td>
                <input
                  type="checkbox"
                  aria-label={`Select ${c.name}`}
                  value={c.id}
                  bind:group={selected}
                  disabled={loading || !c.update_available || batch !== null}
                />
              </td><td>
                <a class="name" href={`/containers/${encodeURIComponent(c.id)}`}>{c.name}</a><span
                  class="sub workload-image"
                >
                  {c.image}
                </span>{#if c.compose_project}<span class="sub">Stack: {c.compose_project}</span>{/if}
              </td><td>
                <a href={agentLink(c.agent_id)} class="host-name" title={`Agent ID: ${c.agent_id}`}>
                  {hostName(c.agent_id, hosts)}
                </a>
              </td><td><Status value={c.runtime_status} /></td><td><ImageStatus container={c} /></td>
              <td><PolicyStatus container={c} /></td>
            </tr>{:else}<tr>
              <td colspan="6" class="empty">
                {loading
                  ? 'Loading inventory…'
                  : error
                    ? 'Inventory could not be loaded.'
                    : containers.length
                      ? 'No containers match these filters.'
                      : 'No workloads reported yet.'}
              </td>
            </tr>{/each}
        </tbody>
      </table>
    </div>
  </section>
</section>

<style>
  .actions,
  .toolbar {
    flex-wrap: wrap;
  }
  .search {
    min-width: 0;
  }
  .host-name {
    color: #c9dadd;
    font-weight: 500;
  }
  .workload-image {
    overflow-wrap: anywhere;
  }
  .table-wrap {
    overflow-x: auto;
  }
</style>
