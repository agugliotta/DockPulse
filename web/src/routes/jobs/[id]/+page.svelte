<script lang="ts">
  import { onMount, onDestroy } from 'svelte';
  import { page } from '$app/state';
  import {
    api,
    jobActionDescription,
    jobActionLabel,
    parsePlan,
    since,
    type Agent,
    type Container,
    type Job,
    type JobEvent
  } from '#lib/api.ts';
  import { agentLink, hostName, loadHostDirectory } from '#lib/hosts.ts';
  import { jobDisplayName } from '#lib/job-display.ts';
  import Status from '#lib/Status.svelte';
  let hosts = $state<ReadonlyMap<string, Agent>>(new Map());
  let workload = $state<Container | undefined>();
  let loading = $state(true);
  let job = $state<Job | null>(null);
  let events = $state<JobEvent[]>([]);
  let error = $state('');
  let source = $state<EventSource | null>(null);
  const host = $derived(job?.agent_id ? hostName(job.agent_id, hosts) : '');
  const active = $derived(Boolean(job && ['queued', 'running'].includes(job.status)));
  const plan = $derived(parsePlan(job?.dry_run_plan));
  async function load() {
    try {
      [job, events] = await Promise.all([
        api<Job>(`/jobs/${page.params.id}`),
        api<JobEvent[]>(`/jobs/${page.params.id}/logs`)
      ]);
      if (job.container_id) {
        void api<Container>(`/containers/${encodeURIComponent(job.container_id)}`, {
          signal: AbortSignal.timeout(3000)
        })
          .then((value) => {
            workload = value;
          })
          .catch(() => {});
      }
      if (['queued', 'running'].includes(job.status)) stream();
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  function stream() {
    source?.close();
    source = new EventSource(`/api/v1/jobs/${page.params.id}/events`);
    source.addEventListener('log', (event) => {
      const e = JSON.parse((event as MessageEvent).data) as JobEvent;
      if (!events.some((v) => v.id === e.id)) events = [...events, e];
      void refreshJob();
    });
  }
  async function refreshJob() {
    job = await api<Job>(`/jobs/${page.params.id}`);
    if (job && !['queued', 'running'].includes(job.status)) source?.close();
  }
  onMount(() => {
    void load();
    void loadHostDirectory().then((directory) => {
      hosts = directory;
    });
  });
  onDestroy(() => source?.close());
</script>

<section class="page">
  {#if job?.correlation_id?.startsWith('batch_')}
    <a class="back-link" href={`/batches/${encodeURIComponent(job.correlation_id)}`}>
      Back to batch progress
    </a>
  {:else}
    <a class="back-link" href="/jobs">← All activity</a>
  {/if}
  {#if job}<header class="page-head">
      <div>
        <span class="eyebrow">{jobActionLabel(job.action)}</span>
        <h1>{jobDisplayName(job, workload, host)}</h1>
        <p>
          {jobActionDescription(job.action)} Requested {since(job.created_at)}{job.requested_by
            ? ` by ${job.requested_by}`
            : ''}.
          {#if host && job.action !== 'self-update'}
            Host: <a class="text-link" href={agentLink(job.agent_id)}>{host}</a>.{/if}
        </p>
      </div>
      <Status value={job.status} />
    </header>
    {#if job.error}<div class="callout errorbox">{job.error}</div>{/if}{#if job.dry_run_plan}<section
        class="panel"
        style="margin-bottom:16px"
      >
        <div class="panel-head">
          <h2>Preview snapshot</h2>
          <span>This is the plan DockPulse would execute if you run Update now</span>
        </div>
        <div style="padding:16px">
          <div class="callout">
            No Docker changes were made. This result is saved for audit, but it does not gate Update now.
          </div>
          {#if plan}
            <div class="plan">
              <div class="plan-summary">
                <div><span>Target</span><strong>{plan.target}</strong></div>
                <div><span>Scope</span><strong>{plan.scope}</strong></div>
              </div>
              <ol class="plan-steps">
                {#each plan.steps as step}<li>{step}</li>{/each}
              </ol>
              {#if plan.warnings?.length}
                <div class="plan-warnings">
                  {#each plan.warnings as warning}<div class="callout">{warning}</div>{/each}
                </div>
              {/if}
            </div>
          {:else}
            <pre>{job.dry_run_plan}</pre>
          {/if}
        </div>
      </section>{/if}
    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>Execution log</h2>
          <span>
            {job.action === 'dry-run'
              ? 'Preview result'
              : active
                ? 'New events appear automatically'
                : 'Recorded agent events'}
          </span>
        </div>
        <span>{events.length} events</span>
      </div>
      <div class="log">
        {#each events as e}<div class="log-row">
            <span>{new Date(e.created_at).toLocaleTimeString()}</span><span class={e.level}>
              {e.level}
            </span><span>{e.message}</span>
          </div>{:else}<div>
            {job.action === 'dry-run'
              ? 'Preview completed. Live execution logs only appear when you run Update now.'
              : active
                ? 'Waiting for agent events…'
                : 'No agent events were recorded.'}
          </div>{/each}
      </div>
    </section>
    <details class="panel tech-fold spaced-panel">
      <summary>Job identifiers</summary>
      <dl class="detail-list">
        <dt>Job ID</dt>
        <dd><code>{job.id}</code></dd>
        <dt>Target key</dt>
        <dd><code>{job.target_key}</code></dd>
        {#if job.correlation_id}<dt>Correlation ID</dt>
          <dd><code>{job.correlation_id}</code></dd>{/if}
      </dl>
    </details>
  {:else if error}<div class="callout errorbox" role="alert">{error}</div>
  {:else if loading}<p class="empty">Loading job…</p>{/if}
</section>
