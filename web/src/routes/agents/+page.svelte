<script lang="ts">
  import { onMount } from 'svelte';
  import { api, since, type Agent, type Container } from '#lib/api.ts';
  import { agentLink } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';
  let agents = $state<Agent[]>([]);
  let containers = $state<Container[]>([]);
  let loading = $state(true);
  let error = $state('');
  let query = $state('');
  let filter = $state('all');
  async function load() {
    loading = true;
    try {
      [agents, containers] = await Promise.all([api<Agent[]>('/agents'), api<Container[]>('/containers')]);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }
  onMount(load);
  const count = (id: string) => containers.filter((c) => c.agent_id === id).length;
  const readyAgents = $derived(agents.filter((a) => a.status === 'healthy' && !a.read_only));
  const attentionAgents = $derived(agents.filter((a) => a.status !== 'healthy' || a.read_only));
  const offlineAgents = $derived(agents.filter((a) => a.status === 'offline'));
  const shown = $derived(
    agents.filter(
      (a) =>
        (filter === 'all' ||
          (filter === 'attention' && (a.status !== 'healthy' || a.read_only)) ||
          (filter === 'offline' && a.status === 'offline')) &&
        [a.name, a.id].join(' ').toLowerCase().includes(query.trim().toLowerCase())
    )
  );
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Fleet</span>
      <h1>Agents</h1>
      <p>Find a Docker host and check whether its agent can run updates.</p>
    </div>
    <button class="btn" disabled={loading} onclick={load}>Refresh agents</button>
  </header>
  {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}
  <div class="grid stats agent-summary">
    <div class="stat">
      <span class="label">Ready</span><strong>
        {loading ? '…' : error && !agents.length ? '—' : readyAgents.length}
      </strong><small>Healthy and writable</small>
    </div>
    <div class="stat" class:attn={attentionAgents.length > 0}>
      <span class="label">Need attention</span><strong>
        {loading ? '…' : error && !agents.length ? '—' : attentionAgents.length}
      </strong><small>Degraded, offline, or read only</small>
    </div>
    <div class="stat">
      <span class="label">Offline</span><strong>
        {loading ? '…' : error && !agents.length ? '—' : offlineAgents.length}
      </strong><small>Included in “Need attention”</small>
    </div>
  </div>
  <div class="toolbar">
    <input
      class="search"
      aria-label="Search agents"
      placeholder="Search by host name or agent ID…"
      bind:value={query}
    />
    <select class="btn" aria-label="Filter agents" bind:value={filter}>
      <option value="all">All agents</option><option value="attention">Need attention</option><option
        value="offline"
      >
        Offline
      </option>
    </select>
  </div>
  <section class="panel" aria-busy={loading}>
    <div class="panel-head">
      <h2>Registered agents</h2>
      <span>{shown.length} of {agents.length}</span>
    </div>
    <div class="table-wrap">
      <table>
        <thead>
          <tr><th>Host</th><th>Health</th><th>Inventory</th><th>Last heartbeat</th><th>Mode</th></tr>
        </thead><tbody>
          {#each shown as a (a.id)}<tr>
              <td>
                <a class="name" href={agentLink(a.id)} title={`Agent ID: ${a.id}`}>{a.name || a.id}</a><span
                  class="sub"
                >
                  {a.version ? `Version ${a.version}` : 'Version unknown'}
                </span>
              </td><td><Status value={a.status} /></td><td>
                {count(a.id)} workloads<span class="sub">synced {since(a.last_sync)}</span>
              </td><td>{since(a.last_heartbeat)}</td><td>
                {#if a.read_only}<Status value="protected" label="Read only" />{:else}<Status
                    value="healthy"
                    label="Updates enabled"
                  />{/if}
              </td>
            </tr>{:else}<tr>
              <td colspan="5" class="empty">
                {loading
                  ? 'Loading agents…'
                  : error
                    ? 'Could not load agents.'
                    : agents.length
                      ? 'No agents match these filters.'
                      : 'No agents registered. Start an agent with the shared bootstrap token.'}
              </td>
            </tr>{/each}
        </tbody>
      </table>
    </div>
  </section>
</section>

<style>
  .agent-summary {
    grid-template-columns: repeat(auto-fit, minmax(135px, 1fr));
  }
</style>
