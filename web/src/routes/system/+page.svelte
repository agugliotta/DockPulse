<script lang="ts">
  import { onMount } from 'svelte';
  import { goto } from '$app/navigation';
  import { api, since, type Job, type SystemInfo } from '#lib/api.ts';
  import { agentLink } from '#lib/hosts.ts';
  import Status from '#lib/Status.svelte';
  import { compareVersions, releaseStatus } from '#lib/releases.ts';

  let system = $state<SystemInfo | null>(null);
  let loading = $state(true);
  let error = $state('');
  let busyAgent = $state('');

  async function load() {
    loading = true;
    error = '';
    try {
      system = await api<SystemInfo>('/system');
    } catch (e) {
      error = (e as Error).message;
    } finally {
      loading = false;
    }
  }

  async function selfUpdate(agentID: string) {
    busyAgent = agentID;
    error = '';
    try {
      const job = await api<Job>(`/agents/${agentID}/self-update`, {
        method: 'POST',
        body: JSON.stringify({ confirm: true, target_version: updateTarget })
      });
      await goto(`/jobs/${job.id}`);
    } catch (e) {
      error = (e as Error).message;
    } finally {
      busyAgent = '';
    }
  }

  onMount(load);

  const latest = $derived(system?.release?.version.replace(/^v/, '') || '');
  const agentLatest = $derived(system?.agent_release?.version || '');
  const updateTarget = $derived(
    system?.target_version === 'latest' ? agentLatest : system?.target_version || ''
  );
  const controlStatus = $derived(releaseStatus(system?.version || '', latest));
</script>

{#if loading}<div class="loading"></div>{/if}
<section class="page">
  <header class="page-head">
    <div>
      <span class="eyebrow">Release management</span>
      <h1>System</h1>
      <p>Compare the control server and agent versions, and manage agent updates.</p>
    </div>
    <button class="btn" disabled={loading} onclick={load}>Refresh</button>
  </header>
  {#if error}<div class="callout errorbox" role="alert">{error}</div>{/if}
  {#if system}
    <div class="release-grid">
      <section class="panel">
        <div class="panel-head">
          <div>
            <h2>Control server</h2>
            <span>Runs the web app and coordinates updates</span>
          </div>
        </div>
        <div class="release-values">
          <div class="stat" class:attn={controlStatus === 'Update available'}>
            <span class="label">Installed control version</span><strong>{system.version || 'Unknown'}</strong>
            <small>{controlStatus}</small>
          </div>
          <div class="stat">
            <span class="label">Latest control release</span><strong>{latest || 'Unknown'}</strong>
            <small>
              {#if latest}
                <a
                  href={`https://github.com/agugliotta/DockPulse/releases/tag/${system.release.tag || system.release.version}`}
                  target="_blank"
                  rel="noreferrer"
                >
                  Release notes
                </a>
                · checked {since(system.release.checked_at)} · cached up to 5 min
              {:else}Release check unavailable{/if}
            </small>
          </div>
        </div>
        {#if !latest}<p class="release-note">
            {system.release?.error || 'Could not check the latest release.'} Update status is unknown.
          </p>{/if}
        <details class="tech-fold">
          <summary>How to update the control server</summary>
          <p>
            Update <code>DOCKPULSE_CONTROL_VERSION</code> in the server's deployment Compose setup. Updating an
            agent does not update the control server.
          </p>
        </details>
      </section>
      <section class="panel">
        <div class="panel-head">
          <div>
            <h2>Agent releases</h2>
            <span>Agents run on your Docker hosts</span>
          </div>
        </div>
        <div class="release-values">
          <div class="stat">
            <span class="label">Latest agent release</span><strong>{agentLatest || 'Unknown'}</strong>
            {#if system.agent_release?.tag}<small>
                <a
                  class="text-link"
                  href={`https://github.com/agugliotta/DockPulse/releases/tag/${system.agent_release.tag}`}
                  target="_blank"
                  rel="noreferrer"
                >
                  Agent release notes
                </a>
              </small>{/if}
          </div>
          <div class="stat">
            <span class="label">Agent update target</span><strong>{updateTarget || 'Unknown'}</strong>
            <small>{system.target_version === 'latest' ? 'Latest verified release' : 'Pinned version'}</small>
          </div>
        </div>
        {#if !agentLatest}<p class="release-note">
            {system.agent_release?.error || 'Agent release check unavailable; latest version is unknown.'}
          </p>{/if}
        {#if system.target_version !== 'latest'}<p class="release-note">
            Updates use this pinned target, even if a newer release exists.
          </p>{/if}
      </section>
    </div>
    <section class="panel spaced-panel">
      <div class="panel-head">
        <div>
          <h2>Agent self-updates</h2>
          <span>Self-update must also be enabled on the host.</span>
        </div>
      </div>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>Host</th><th>Version</th><th>Server compatibility</th><th>Health & access</th><th>
                Action
              </th>
            </tr>
          </thead>
          <tbody>
            {#each system.agents as agent (agent.id)}
              {@const targetComparison = compareVersions(agent.version, updateTarget)}
              {@const agentReleaseStatus = releaseStatus(agent.version, agentLatest)}
              <tr>
                <td>
                  <a class="name" href={agentLink(agent.id)} title={`Agent ID: ${agent.id}`}>
                    {agent.name || agent.id}
                  </a>
                </td>
                <td>
                  <span class="version-token">{agent.version || 'Unknown'}</span>
                  <div class="release-status">
                    <Status
                      value={agentReleaseStatus === 'Up to date' ? 'healthy' : agentReleaseStatus}
                      label={agentReleaseStatus}
                    />
                  </div>
                </td>
                <td>
                  <strong>{agent.compatibility?.status || 'unknown'}</strong>
                  <span class="sub">
                    {agent.compatibility?.reason || 'Compatibility has not been verified.'}
                  </span>
                </td>
                <td>
                  <Status value={agent.status} /><span class="sub">
                    {agent.read_only ? 'Read only' : 'Writable'} · {since(agent.last_heartbeat)}
                  </span>
                </td>
                <td>
                  <button
                    class="btn primary"
                    disabled={agent.status === 'offline' ||
                      agent.read_only ||
                      busyAgent !== '' ||
                      !updateTarget ||
                      targetComparison === 0 ||
                      (targetComparison !== null && targetComparison > 0)}
                    onclick={() => selfUpdate(agent.id)}
                  >
                    {busyAgent === agent.id
                      ? 'Starting...'
                      : targetComparison === 0
                        ? 'At target version'
                        : targetComparison !== null && targetComparison > 0
                          ? 'Target is older'
                          : updateTarget
                            ? `Update to ${updateTarget}`
                            : 'Version unverified'}
                  </button>
                  {#if agent.status === 'offline'}<span class="sub">Agent offline</span>
                  {:else if agent.read_only}<span class="sub">Read-only mode blocks updates</span>{/if}
                </td>
              </tr>
            {:else}
              <tr><td colspan="5" class="empty">No agents registered yet.</td></tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>
  {/if}
</section>

<style>
  .release-grid {
    display: grid;
    gap: 16px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .release-values {
    display: grid;
    gap: 12px;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    padding: 14px;
  }
  .release-values .stat {
    min-width: 0;
    min-height: 0;
    padding: 12px;
  }
  .release-values .stat strong {
    font-size: clamp(18px, 2.5vw, 28px);
    overflow-wrap: anywhere;
  }
  .release-note {
    margin: 0;
    padding: 0 14px 14px;
    color: var(--muted);
    font-size: 13px;
  }
  .release-status {
    margin-top: 5px;
  }
  .stat a {
    color: var(--cyan);
    text-decoration: underline;
  }
  @media (max-width: 760px) {
    .release-grid {
      grid-template-columns: 1fr;
    }
  }
</style>
