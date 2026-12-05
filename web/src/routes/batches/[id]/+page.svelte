<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { api, batchCounts, type Agent, type UpdateBatch, type Container } from '#lib/api.ts';
  import { hostName, loadHostDirectory } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';
  import BulkUpdate from '#lib/BulkUpdate.svelte';
  let hosts = $state<ReadonlyMap<string, Agent>>(new Map());
  onMount(() => {
    void loadHostDirectory().then((directory) => {
      hosts = directory;
    });
  });
  let batch = $state<UpdateBatch | null>(null);
  let error = $state('');
  let stopping = $state(false);
  let retrying = $state(false);
  let retry = $state<Container[] | null>(null);
  const failed = $derived(
    batch?.entries.filter(
      (e) =>
        e.status === 'failed' &&
        !batch?.entries.some((p) => p.agent_id === e.agent_id && ['unknown', 'paused'].includes(p.status))
    ) ?? []
  );
  $effect(() => {
    const batchID = page.params.id || '';
    batch = null;
    retry = null;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await api<UpdateBatch>(`/batches/${encodeURIComponent(batchID)}`, {
          signal: AbortSignal.timeout(15000)
        });
        if (!disposed) {
          batch = result;
          error = '';
        }
      } catch (e) {
        if (!disposed) error = (e as Error).message;
      } finally {
        if (!disposed) timer = setTimeout(load, 1500);
      }
    }
    void load();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  });
  async function stop() {
    stopping = true;
    try {
      batch = await api<UpdateBatch>(`/batches/${page.params.id}/stop`, { method: 'POST', body: '{}' });
    } catch (e) {
      error = (e as Error).message;
    } finally {
      stopping = false;
    }
  }
  async function reviewFailed() {
    retrying = true;
    try {
      const targets: Container[] = [];
      for (const e of failed)
        targets.push(await api<Container>(`/containers/${encodeURIComponent(e.container_id)}`));
      retry = targets;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      retrying = false;
    }
  }
</script>

<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Saved execution</span>
      <h1>Batch progress</h1>
      <p>Track each workload in this batch. You can leave this page while updates run.</p>
    </div>
    <a class="back-link" href="/jobs">← All activity</a>
  </header>
  {#if error}<div class="callout errorbox" role="alert">
      Could not refresh progress: {error}. The server continues independently.
    </div>{/if}
  {#if batch}
    <div class="callout" role="status">
      <strong>{batch.entries.length} workloads · {batch.status}</strong>
      <p>{batchCounts(batch)}</p>
      {#if batch.status === 'running'}<button
          class="btn"
          disabled={stopping || batch.stop_requested}
          onclick={stop}
        >
          {batch.stop_requested ? 'Stopping after current update…' : 'Stop after current update'}
        </button>
      {:else if failed.length}<button
          class="btn"
          disabled={retrying || retry !== null}
          onclick={reviewFailed}
        >
          Review failed updates ({failed.length})
        </button>{/if}
    </div>
    {#if retry}<BulkUpdate
        targets={retry}
        {hosts}
        onclose={() => {
          retry = null;
        }}
      />{/if}
    <section class="panel">
      <div class="table-wrap">
        <table>
          <thead><tr><th>Workload</th><th>Host / scope</th><th>Result</th></tr></thead>
          <tbody>
            {#each batch.entries as entry}<tr>
                <td><strong>{entry.name}</strong></td><td>
                  <span title={`Agent ID: ${entry.agent_id}`}>{hostName(entry.agent_id, hosts)}</span><span
                    class="sub"
                  >
                    {entry.scope}
                  </span>
                </td>
                <td>
                  <Status value={entry.status} /><span class="sub">{entry.message}</span>{#if entry.job_id}<a
                      href={`/jobs/${entry.job_id}`}
                    >
                      View job
                    </a>{/if}
                </td>
              </tr>{/each}
          </tbody>
        </table>
      </div>
    </section>
  {:else if !error}<p class="empty">Loading batch…</p>{/if}
</section>

<style>
  .table-wrap {
    overflow-x: auto;
  }
</style>
