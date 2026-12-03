<script lang="ts">
  import { onMount } from 'svelte';
  import { api, imageVersion, short, allowsSensitiveUpdates, type Container } from '#lib/api.ts';
  import Status from '#lib/Status.svelte';
  import PolicyStatus from '#lib/PolicyStatus.svelte';
  import ImageStatus from '#lib/ImageStatus.svelte';
  import BatchList from '#lib/BatchList.svelte';
  import BulkUpdate from '#lib/BulkUpdate.svelte';
  let selected = $state<string[]>([]);
  let batch = $state<Container[] | null>(null);
  let containers = $state<Container[]>([]);
  const available = $derived(containers.filter((c) => c.update_available));
  let query = $state('');
  let filter = $state('all');
  let loading = $state(true);
  let error = $state('');
  async function load() {
    loading = true;
    error = '';
    selected = [];
    try {
      containers = await api<Container[]>('/containers');
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  onMount(load);
  async function closeBatch() {
    batch = null;
    selected = [];
    await load();
  }
  const shown = $derived(
    containers.filter(
      (c) =>
        (!query || `${c.name} ${c.image} ${c.compose_project}`.toLowerCase().includes(query.toLowerCase())) &&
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
      <p>Runtime state, image provenance and management policy.</p>
    </div>
    <div class="actions">
      <button class="btn" disabled={loading || batch !== null} onclick={load}>Reload inventory</button>
      <button
        class="btn primary"
        disabled={loading || batch !== null || !available.length}
        onclick={() => {
          batch = [...available];
        }}>Review all updates ({available.length})</button
      >
    </div>
  </header>
  <BatchList />
  {#if batch}<BulkUpdate targets={batch} onclose={closeBatch} />{/if}
  <div class="toolbar">
    <input class="search" bind:value={query} placeholder="Search container, image or stack…" /><select
      class="btn"
      bind:value={filter}
      ><option value="all">All workloads</option><option value="updates">Updates available</option><option
        value="protected">Protected</option
      ><option value="ignored">Ignored</option></select
    >
  </div>
  <div class="actions" style="margin-bottom: 16px">
    <button
      class="btn"
      disabled={loading || batch !== null || !shown.some((c) => c.update_available)}
      onclick={() => {
        selected = shown.filter((c) => c.update_available).map((c) => c.id);
      }}>Select updates in view</button
    >
    <button
      class="btn"
      disabled={loading || batch !== null || !selected.length}
      onclick={() => {
        selected = [];
      }}>Clear selection</button
    >
    <button
      class="btn primary"
      disabled={loading || batch !== null || !selected.length}
      onclick={() => {
        batch = containers.filter((c) => selected.includes(c.id));
      }}>Review selected ({selected.length})</button
    >
  </div>
  {#if error}<div class="callout errorbox">{error}</div>{/if}
  <section class="panel">
    <div class="panel-head">
      <h2>Inventory</h2>
      <span>{shown.length} of {containers.length}</span>
    </div>
    <div class="table-wrap">
      <table>
        <thead
          ><tr
            ><th>Select</th><th>Workload</th><th>Agent</th><th>Runtime</th><th>Digest path</th><th
              >Management</th
            ></tr
          ></thead
        ><tbody
          >{#each shown as c}<tr
              ><td
                ><input
                  type="checkbox"
                  aria-label={`Select ${c.name}`}
                  value={c.id}
                  bind:group={selected}
                  disabled={loading || !c.update_available || batch !== null}
                /></td
              ><td
                ><a class="name" href={`/containers/${encodeURIComponent(c.id)}`}>{c.name}</a><span
                  class="sub">{c.image}</span
                ></td
              ><td><a href={`/agents/${c.agent_id}`} class="mono">{c.agent_id}</a></td><td
                ><Status value={c.runtime_status} /></td
              ><td>
                <div class="version-flow">
                  <strong>{imageVersion(c)}</strong>
                  <div class="path">
                    <span class="version-token">local {short(c.current_digest)}</span><span class="arrow"
                      >-&gt;</span
                    ><span class="version-token target">registry {short(c.remote_digest)}</span>
                  </div>
                  <span class="sub"
                    >{!c.current_digest || !c.remote_digest
                      ? 'Digest comparison unavailable'
                      : c.update_available
                        ? 'Registry digest changed'
                        : 'No digest change'}</span
                  >
                  <ImageStatus container={c} />
                </div>
              </td><td><PolicyStatus container={c} /><span class="sub">{c.management_kind}</span></td></tr
            >{:else}<tr><td colspan="6" class="empty">No containers match this view.</td></tr>{/each}</tbody
        >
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
  .table-wrap {
    overflow-x: auto;
  }
</style>
