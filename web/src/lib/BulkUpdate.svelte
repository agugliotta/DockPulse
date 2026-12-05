<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { api, type Agent, type Container, type UpdateBatch, type UpdatePreflight } from '#lib/api.ts';
  import { hostName } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';

  let {
    targets,
    hosts,
    onclose
  }: { targets: Container[]; hosts: ReadonlyMap<string, Agent>; onclose: () => void } = $props();
  type Entry = {
    container: Container;
    scope: string;
    status: string;
    message: string;
  };
  let entries = $state<Entry[]>([]);
  let reviewing = $state(true);
  let submitting = $state(false);
  let error = $state('');
  let requestID = '';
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
    requestID = Array.from(crypto.getRandomValues(new Uint8Array(16)), (v) =>
      v.toString(16).padStart(2, '0')
    ).join('');
    const services = new Set<string>();
    entries = targets.map((container) => ({
      container,
      scope: container.management_kind === 'compose' ? 'service' : 'container',
      status: 'checking',
      message: ''
    }));
    for (const entry of entries) {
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
    if (reviewing || submitting || !ready.length) return;
    submitting = true;
    error = '';
    try {
      const batch = await api<UpdateBatch>('/batches', {
        method: 'POST',
        body: JSON.stringify({
          confirm: true,
          request_id: requestID,
          container_ids: ready.map((e) => e.container.id)
        }),
        signal: AbortSignal.timeout(30000)
      });
      await goto(`/batches/${batch.id}`);
    } catch (e) {
      error = `${(e as Error).message} Check saved batches in Activity before creating another batch.`;
    } finally {
      submitting = false;
    }
  }
</script>

<section class="panel batch" aria-label="Batch updates">
  <div class="panel-head">
    <div>
      <h2>Review updates</h2>
      <span>
        {reviewing
          ? 'Checking policies and agent availability…'
          : `${ready.length} updates ready · ${entries.length - ready.length} excluded`}
      </span>
    </div>
    <button class="btn" disabled={submitting} onclick={onclose}>Cancel</button>
  </div>
  <div class="batch-body">
    <p>
      Updates run one at a time and continue after confirmed failures. An unavailable agent or uncertain
      outcome pauses only that agent; other hosts continue. Each Compose service is updated once, including
      its replicas. Services may briefly disconnect.
    </p>
    <p>
      The batch and its progress are saved on the server. You can open jobs, navigate away or close this page;
      updates continue in the background.
      <a href="/jobs" target="_blank" rel="noreferrer">Open Jobs</a>
    </p>
    <div class="table-wrap">
      <table>
        <thead><tr><th>Workload</th><th>Host / scope</th><th>Result</th></tr></thead>
        <tbody>
          {#each entries as entry}<tr>
              <td><strong>{entry.container.name}</strong><span class="sub">{entry.container.image}</span></td>
              <td>
                <span title={`Agent ID: ${entry.container.agent_id}`}>
                  {hostName(entry.container.agent_id, hosts)}
                </span><span class="sub">
                  {entry.scope}{entry.container.compose_service
                    ? ` · ${entry.container.compose_service}`
                    : ''}
                </span>
              </td>
              <td><Status value={entry.status} /><span class="sub">{entry.message}</span></td>
            </tr>{/each}
        </tbody>
      </table>
    </div>
    {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}
    <button class="btn primary" disabled={reviewing || submitting || !ready.length} onclick={run}>
      {submitting ? 'Saving batch…' : `Confirm ${ready.length} updates`}
    </button>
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
