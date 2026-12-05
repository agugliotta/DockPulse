<script lang="ts">
  import { onMount } from 'svelte';
  import {
    api,
    jobActionDescription,
    jobActionLabel,
    since,
    type Agent,
    type Container,
    type Job
  } from '#lib/api.ts';
  import { agentLink, hostName } from '#lib/hosts.ts';
  import { jobDisplayName } from '#lib/job-display.ts';
  import ImageStatus from '#lib/ImageStatus.svelte';
  import PolicyStatus from '#lib/PolicyStatus.svelte';
  let agents = $state<Agent[]>([]);
  let containers = $state<Container[]>([]);
  let jobs = $state<Job[]>([]);
  let loading = $state(true);
  let error = $state('');
  let loaded = $state(false);
  async function load() {
    loading = true;
    error = '';
    try {
      [agents, containers, jobs] = await Promise.all([
        api<Agent[]>('/agents'),
        api<Container[]>('/containers'),
        api<Job[]>('/jobs?limit=20')
      ]);
      loaded = true;
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  onMount(load);
  const orderedJobs = $derived(
    [...jobs].sort((a, b) => new Date(b.created_at).getTime() - new Date(a.created_at).getTime())
  );
  const hosts = $derived(new Map(agents.map((agent) => [agent.id, agent])));
  const workloads = $derived(new Map(containers.map((item) => [item.id, item])));
  const updates = $derived(containers.filter((c) => c.update_available && !c.ignored));
  const healthyAgents = $derived(agents.filter((a) => a.status === 'healthy'));
  const degradedAgents = $derived(agents.filter((a) => a.status === 'degraded'));
  const offlineAgents = $derived(agents.filter((a) => a.status === 'offline'));
  const readOnlyAgents = $derived(agents.filter((a) => a.read_only));
  const updateJobs = $derived(orderedJobs.filter((j) => j.action === 'update'));
  const previewJobs = $derived(orderedJobs.filter((j) => j.action === 'dry-run'));
  const selfUpdateJobs = $derived(orderedJobs.filter((j) => j.action === 'self-update'));
  const failedJobs = $derived(orderedJobs.filter((j) => j.status === 'failed'));
  const online = $derived(agents.filter((a) => a.status === 'healthy').length);
  const active = $derived(jobs.filter((j) => ['queued', 'running'].includes(j.status)).length);
  const activityFeed = $derived(orderedJobs.slice(0, 8));
  const share = (value: number, total: number) =>
    total && value > 0 ? Math.max(6, Math.round((value / total) * 100)) : 0;
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Fleet operations</span>
      <h1>System overview</h1>
      <p>See which workloads have updates and which Docker hosts need attention.</p>
    </div>
    <div class="actions"><button class="btn" disabled={loading} onclick={load}>Refresh</button></div>
  </header>
  {#if error}<div class="callout errorbox" role="alert">
      {error}{loaded ? ' Showing the last successful refresh.' : ''}
    </div>{/if}
  <div class="grid stats">
    <div class="stat">
      <span class="label">Healthy agents</span><strong>
        {loaded ? online : '—'}{#if loaded}<small> / {agents.length}</small>{/if}
      </strong><small>{loaded ? `${agents.length - online} not healthy` : 'Agent health unavailable'}</small>
    </div>
    <div class="stat">
      <span class="label">Workloads</span><strong>{loaded ? containers.length : '—'}</strong><small>
        {loaded ? `Across ${agents.length} registered agents` : 'No inventory data yet'}
      </small>
    </div>
    <div class="stat attn">
      <span class="label">Image updates</span><strong>{loaded ? updates.length : '—'}</strong><small>
        {loaded ? 'Excludes ignored workloads' : 'No image data yet'}
      </small>
    </div>
    <div class="stat">
      <span class="label">Active jobs</span><strong>{loaded ? active : '—'}</strong><small>
        {loaded ? (active ? 'Running or queued' : 'None running or queued') : 'Activity unavailable'}
      </small>
    </div>
  </div>
  <section class="panel">
    <div class="panel-head">
      <div>
        <h2>Workloads with image updates</h2>
        <span>
          {updates.length > 8 ? `Showing 8 of ${updates.length}. ` : ''}Some updates may be blocked by policy.
        </span>
      </div>
      <a class="btn" href="/containers?filter=updates">View all updates</a>
    </div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr><th>Workload</th><th>Host</th><th>Image status</th><th>Update policy</th></tr>
        </thead><tbody>
          {#each updates.slice(0, 8) as c}<tr>
              <td>
                <a class="name" href={`/containers/${encodeURIComponent(c.id)}`}>{c.name}</a><span
                  class="sub"
                >
                  {c.image}
                </span>
              </td><td>
                <a href={agentLink(c.agent_id)} title={`Agent ID: ${c.agent_id}`}>
                  {hostName(c.agent_id, hosts)}
                </a>
                {#if c.compose_project}<span class="sub">Stack: {c.compose_project}</span>{/if}
              </td><td><ImageStatus container={c} /></td><td><PolicyStatus container={c} /></td>
            </tr>{:else}<tr>
              <td colspan="4" class="empty">
                {loading
                  ? 'Checking inventory…'
                  : error
                    ? 'Could not load image updates.'
                    : 'No image updates found in the last inventory.'}
              </td>
            </tr>{/each}
        </tbody>
      </table>
    </div>
  </section>
  <div class="grid analytics-grid">
    <section class="panel analytics-panel">
      <div class="panel-head">
        <div>
          <h2>Fleet signals</h2>
          <span>Simple health and change mix for the last sync window</span>
        </div>
      </div>
      <div class="analytics-cards">
        <article class="analytics-card">
          <div class="analytics-card-head">
            <div>
              <h3>Agent health</h3>
              <span>Where the fleet is stable or needs review</span>
            </div>
            <strong>{agents.length}</strong>
          </div>
          <div class="metric-list">
            <div class="metric-row">
              <div><span>Healthy</span><strong>{healthyAgents.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill healthy"
                  style={`width:${share(healthyAgents.length, agents.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Degraded</span><strong>{degradedAgents.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill warn"
                  style={`width:${share(degradedAgents.length, agents.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Offline</span><strong>{offlineAgents.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill danger"
                  style={`width:${share(offlineAgents.length, agents.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Read only</span><strong>{readOnlyAgents.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill neutral"
                  style={`width:${share(readOnlyAgents.length, agents.length)}%`}
                ></div>
              </div>
            </div>
          </div>
        </article>
        <article class="analytics-card">
          <div class="analytics-card-head">
            <div>
              <h3>Recent change mix</h3>
              <span>What this overview has seen recently</span>
            </div>
            <strong>{orderedJobs.length}</strong>
          </div>
          <div class="metric-list">
            <div class="metric-row">
              <div><span>Updates</span><strong>{updateJobs.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill"
                  style={`width:${share(updateJobs.length, orderedJobs.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Previews</span><strong>{previewJobs.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill muted"
                  style={`width:${share(previewJobs.length, orderedJobs.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Self updates</span><strong>{selfUpdateJobs.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill blue"
                  style={`width:${share(selfUpdateJobs.length, orderedJobs.length)}%`}
                ></div>
              </div>
            </div>
            <div class="metric-row">
              <div><span>Failures</span><strong>{failedJobs.length}</strong></div>
              <div class="metric-track">
                <div
                  class="metric-fill danger"
                  style={`width:${share(failedJobs.length, orderedJobs.length)}%`}
                ></div>
              </div>
            </div>
          </div>
        </article>
      </div>
    </section>
  </div>
  <section class="panel" style="margin-top:16px">
    <div class="panel-head">
      <div>
        <h2>Recent activity</h2>
        <span>Changes and previews in one chronological feed</span>
      </div>
      <a href="/jobs" class="btn">All activity</a>
    </div>
    <ul class="activity compact activity-feed">
      {#each activityFeed as j}<li>
          <i
            class:success={j.status === 'succeeded'}
            class:failure={j.status === 'failed'}
            class:inspection={j.action === 'dry-run'}
          ></i>
          <div>
            <div class="activity-topline">
              <span class={`activity-chip ${j.action}`}>{jobActionLabel(j.action)}</span>
              <span class="activity-meta">{j.status}</span>
              <span class="activity-meta">{since(j.created_at)}</span>
            </div>
            <a href={`/jobs/${encodeURIComponent(j.id)}`}>
              <strong>
                {jobDisplayName(j, workloads.get(j.container_id || ''), hostName(j.agent_id, hosts))}
              </strong>
            </a>
            <small>{jobActionDescription(j.action)} · requested by {j.requested_by}</small>
          </div>
        </li>{:else}<li><div class="empty">No activity yet.</div></li>{/each}
    </ul>
  </section>
</section>
