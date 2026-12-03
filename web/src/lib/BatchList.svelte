<script lang="ts">
  import { onMount } from 'svelte';
  import { api, batchCounts, since, type UpdateBatch } from '#lib/api.ts';
  import Status from '#lib/Status.svelte';
  let batches = $state<UpdateBatch[]>([]);
  let error = $state('');
  onMount(() => {
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    async function load() {
      try {
        const result = await api<UpdateBatch[]>('/batches');
        if (!disposed) {
          batches = result;
          error = '';
        }
      } catch (e) {
        if (!disposed) error = (e as Error).message;
      } finally {
        if (!disposed) timer = setTimeout(load, 5000);
      }
    }
    void load();
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  });
</script>

{#if batches.length || error}
  <section class="panel" style="margin-bottom:20px" aria-label="Saved batches">
    <div class="panel-head">
      <h2>Saved update batches</h2>
      <span>Progress survives navigation and restarts</span>
    </div>
    {#if error}<div class="callout errorbox">Could not refresh batches: {error}</div>{/if}
    <div class="table-wrap">
      <table>
        <thead><tr><th>Batch</th><th>Status</th><th>Progress</th></tr></thead>
        <tbody
          >{#each batches as batch}<tr>
              <td
                ><a class="name" href={`/batches/${batch.id}`}
                  >View batch · {batch.entries.length} workloads</a
                ><span class="sub">{since(batch.created_at)} · {batch.requested_by}</span></td
              >
              <td
                ><Status value={batch.status} />{#if batch.stop_requested}<span class="sub"
                    >Stop requested</span
                  >{/if}</td
              >
              <td>{batchCounts(batch)}</td>
            </tr>{/each}</tbody
        >
      </table>
    </div>
  </section>
{/if}

<style>
  .table-wrap {
    overflow-x: auto;
  }
</style>
