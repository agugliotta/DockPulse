<script lang="ts">
  import { onMount } from 'svelte';
  import { api, jobActionLabel, since, type Agent, type Container, type Job } from '#lib/api.ts';
  import { hostName, loadHostDirectory } from '#lib/hosts.ts';
  import { jobDisplayName } from '#lib/job-display.ts';
  import BatchList from '#lib/BatchList.svelte';
  import Status from '#lib/Status.svelte';

  let jobs = $state<Job[]>([]);
  let hosts = $state<ReadonlyMap<string, Agent>>(new Map());
  let workloads = $state<ReadonlyMap<string, Container>>(new Map());
  let loading = $state(true);
  let error = $state('');
  let query = $state('');
  let status = $state('');
  let action = $state('');

  async function load() {
    loading = true;
    error = '';
    try {
      const [recent, directory, inventory] = await Promise.all([
        api<Job[]>('/jobs?limit=200'),
        loadHostDirectory(),
        api<Container[]>('/containers', { signal: AbortSignal.timeout(3000) }).catch(() => [])
      ]);
      jobs = recent;
      hosts = directory;
      workloads = new Map(inventory.map((item) => [item.id, item]));
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  onMount(load);

  const entries = $derived(
    jobs.map((job) => {
      const host = hostName(job.agent_id, hosts);
      return { job, host, name: jobDisplayName(job, workloads.get(job.container_id || ''), host) };
    })
  );
  const shown = $derived(
    entries.filter(
      ({ job, host, name }) =>
        (!status || job.status === status) &&
        (!action || job.action === action) &&
        [name, host, job.id, job.target_key, job.requested_by]
          .join(' ')
          .toLowerCase()
          .includes(query.trim().toLowerCase())
    )
  );
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Audit trail</span>
      <h1>Activity</h1>
      <p>See what ran, where it ran, and how it ended.</p>
    </div>
    <button class="btn" disabled={loading} onclick={load}>Refresh activity</button>
  </header>
  <BatchList />
  {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}
  <div class="toolbar">
    <input
      class="search"
      aria-label="Search activity"
      placeholder="Search workload, host, or job ID…"
      bind:value={query}
    />
    <select class="btn" aria-label="Filter activity by status" bind:value={status}>
      <option value="">All statuses</option>
      <option value="failed">Failed</option><option value="running">Running</option>
      <option value="queued">Queued</option><option value="succeeded">Succeeded</option>
      {#each [...new Set(jobs.map((job) => job.status))]
        .filter((value) => !['failed', 'running', 'queued', 'succeeded'].includes(value))
        .sort() as value (value)}
        <option {value}>{value}</option>
      {/each}
    </select>
    <select class="btn" aria-label="Filter activity by action" bind:value={action}>
      <option value="">All actions</option>
      <option value="update">Workload update</option><option value="dry-run">Preview</option>
      <option value="self-update">Agent self-update</option>
    </select>
  </div>
  <section class="panel" aria-busy={loading}>
    <div class="panel-head">
      <h2>Jobs</h2>
      <span>{shown.length} of {jobs.length} recent jobs</span>
    </div>
    <div class="table-wrap">
      <table>
        <thead><tr><th>Target</th><th>Action</th><th>Result</th><th>Requested</th></tr></thead>
        <tbody>
          {#each shown as { job, host, name } (job.id)}
            <tr>
              <td
                ><a class="name" href={`/jobs/${encodeURIComponent(job.id)}`} title={job.id}>{name}</a>
                {#if host && host !== name}<span class="sub">{host}</span>{/if}
              </td>
              <td>{jobActionLabel(job.action)}</td>
              <td><Status value={job.status} /></td>
              <td
                ><time datetime={job.created_at} title={new Date(job.created_at).toLocaleString()}
                  >{since(job.created_at)}</time
                >
                {#if job.requested_by}<span class="sub">by {job.requested_by}</span>{/if}
              </td>
            </tr>
          {:else}
            <tr
              ><td colspan="4" class="empty"
                >{loading
                  ? 'Loading activity…'
                  : error
                    ? 'Activity unavailable.'
                    : jobs.length
                      ? 'No jobs match these filters.'
                      : 'No operations recorded yet.'}</td
              ></tr
            >
          {/each}
        </tbody>
      </table>
    </div>
  </section>
</section>
