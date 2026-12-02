<script lang="ts">
  import { onMount, onDestroy } from 'svelte';
  import { beforeNavigate } from '$app/navigation';
  import { api, type Container, type Job, type UpdatePreflight } from '#lib/api.ts';
  import Status from '#lib/Status.svelte';

  let { targets, onclose }: { targets: Container[]; onclose: () => void } = $props();
  type Entry = {
    container: Container;
    scope: string;
    status: string;
    message: string;
    job?: Job;
  };
  let entries = $state<Entry[]>([]);
  let reviewing = $state(true);
  let running = $state(false);
  let started = $state(false);
  let stopRequested = $state(false);
  let disposed = false;
  const ready = $derived(entries.filter((entry) => entry.status === 'ready'));

  const path = (entry: Entry) => `/containers/${encodeURIComponent(entry.container.id)}`;
  async function check(entry: Entry) {
    const pf = await api<UpdatePreflight>(`${path(entry)}/preflight?scope=${entry.scope}`, {
      signal: AbortSignal.timeout(15000)
    });
    if (!pf.can_update)
      throw new Error(
        pf.checks
          .filter((c) => c.status === 'block')
          .map((c) => c.message)
          .join(' ') || 'Update blocked.'
      );
    return pf.checks
      .filter((c) => c.status === 'warn')
      .map((c) => c.message)
      .join(' ');
  }

  onMount(async () => {
    const services = new Set<string>();
    entries = targets.map((container) => ({
      container,
      scope: container.management_kind === 'compose' ? 'service' : 'container',
      status: 'checking',
      message: ''
    }));
    for (const entry of entries) {
      if (disposed) return;
      const c = entry.container;
      const key =
        c.management_kind === 'compose'
          ? JSON.stringify([c.agent_id, c.compose_project, c.compose_service])
          : c.id;
      if (services.has(key)) {
        entry.status = 'excluded';
        entry.message = 'Included through another replica of this Compose service.';
        continue;
      }
      services.add(key);
      try {
        if (!c.update_available || !c.current_digest || !c.remote_digest)
          throw new Error('No verified update is available.');
        entry.message = await check(entry);
        entry.status = 'ready';
      } catch (e) {
        entry.status = 'excluded';
        entry.message = (e as Error).message;
      }
    }
    reviewing = false;
  });

  async function run() {
    if (reviewing || running || started || !ready.length) return;
    started = true;
    running = true;
    // shortcut: this queue lives in Inventory; use a persisted server queue if batches must survive closing it.
    for (const entry of entries) {
      if (disposed || stopRequested) break;
      if (entry.status !== 'ready') continue;
      entry.status = 'checking';
      try {
        const current = await api<Container>(path(entry), { signal: AbortSignal.timeout(15000) });
        if (!current.update_available || !current.current_digest || !current.remote_digest) {
          entry.status = 'skipped';
          entry.message = 'No verified update is available anymore.';
          continue;
        }
        await check(entry);
        if (disposed || stopRequested) {
          entry.status = 'not-started';
          entry.message = 'Batch stopped before this update started.';
          break;
        }
        entry.status = 'running';
        entry.message = 'Starting update…';
        entry.job = await api<Job>(`${path(entry)}/update`, {
          method: 'POST',
          body: JSON.stringify({ scope: entry.scope, confirm: true }),
          signal: AbortSignal.timeout(30000)
        });
        const deadline = Date.now() + 25 * 60 * 1000;
        while (['queued', 'running'].includes(entry.job.status)) {
          if (disposed) return;
          if (Date.now() > deadline)
            throw new Error('Timed out waiting for completion. Check Jobs before retrying.');
          await new Promise((resolve) => setTimeout(resolve, 1500));
          if (disposed) return;
          entry.job = await api<Job>(`/jobs/${encodeURIComponent(entry.job.id)}`, {
            signal: AbortSignal.timeout(15000)
          });
        }
        if (entry.job.status !== 'succeeded')
          throw new Error(entry.job.error || `Update ended with status ${entry.job.status}.`);
        entry.status = 'succeeded';
        entry.message = 'Update completed.';
      } catch (e) {
        entry.status = 'stopped';
        entry.message = `${(e as Error).message} Batch stopped. Check Jobs before retrying; an accepted update may still be running.`;
        stopRequested = true;
      }
    }
    for (const entry of entries) {
      if (entry.status === 'ready') {
        entry.status = 'not-started';
        entry.message = 'Batch stopped before this update started.';
      }
    }
    running = false;
  }

  beforeNavigate(({ cancel }) => {
    if (running) cancel();
  });
  onDestroy(() => {
    disposed = true;
  });
</script>

<svelte:window
  onbeforeunload={(event) => {
    if (running) {
      event.preventDefault();
      event.returnValue = '';
    }
  }}
/>

<section class="panel batch" aria-label="Batch updates">
  <div class="panel-head">
    <div>
      <h2>{started ? 'Batch progress' : 'Review updates'}</h2>
      <span
        >{reviewing
          ? 'Checking policies and agent availability…'
          : started
            ? `${entries.filter((e) => e.status === 'succeeded').length} completed`
            : `${ready.length} updates ready · ${entries.length - ready.length} excluded`}</span
      >
    </div>
    {#if !running}<button class="btn" onclick={onclose}>{started ? 'Done' : 'Cancel'}</button>{/if}
  </div>
  <div class="batch-body">
    <p>
      Updates run one at a time and stop on the first failure. Each Compose service is updated once, including
      its replicas. Services may briefly disconnect.
    </p>
    <p>
      Keep this page open until the batch finishes. Started updates are recorded in Jobs and continue if you
      close the page; remaining updates will not start.
      <a href="/jobs" target="_blank" rel="noreferrer">Open Jobs</a>
    </p>
    <div class="table-wrap">
      <table>
        <thead><tr><th>Workload</th><th>Agent / scope</th><th>Result</th></tr></thead>
        <tbody
          >{#each entries as entry}<tr>
              <td><strong>{entry.container.name}</strong><span class="sub">{entry.container.image}</span></td>
              <td
                >{entry.container.agent_id}<span class="sub"
                  >{entry.scope}{entry.container.compose_service
                    ? ` · ${entry.container.compose_service}`
                    : ''}</span
                ></td
              >
              <td
                ><Status value={entry.status} /><span class="sub">{entry.message}</span>{#if entry.job}<a
                    href={`/jobs/${entry.job.id}`}
                    target="_blank"
                    rel="noreferrer">View job</a
                  >{/if}</td
              >
            </tr>{/each}</tbody
        >
      </table>
    </div>
    {#if !started}<button class="btn primary" disabled={reviewing || !ready.length} onclick={run}
        >Confirm {ready.length} updates</button
      >
    {:else if running}<button
        class="btn"
        disabled={stopRequested}
        onclick={() => {
          stopRequested = true;
        }}>{stopRequested ? 'Stopping after current update…' : 'Stop after current update'}</button
      >
    {:else}<p role="status">
        {stopRequested
          ? 'Batch stopped. Review the results before starting another batch.'
          : 'Batch finished.'}
      </p>{/if}
  </div>
</section>

<style>
  .batch {
    margin-bottom: 20px;
  }
  .batch-body {
    padding: 0 20px 20px;
  }
  .batch-body p {
    color: var(--muted);
    line-height: 1.5;
  }
  .table-wrap {
    overflow-x: auto;
    margin: 16px 0;
  }
</style>
