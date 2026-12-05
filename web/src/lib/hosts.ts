import { api, type Agent } from '#lib/api.ts';

export function hostName(agentID: string, agents: ReadonlyMap<string, Agent>): string {
  return agents.get(agentID)?.name?.trim() || agentID;
}

export function agentLink(agentID: string): string {
  return `/agents/${encodeURIComponent(agentID)}`;
}

export async function loadHostDirectory(): Promise<ReadonlyMap<string, Agent>> {
  try {
    const agents = await api<Agent[]>('/agents', { signal: AbortSignal.timeout(3000) });
    return new Map(agents.map((agent) => [agent.id, agent]));
  } catch {
    // Names are display metadata; inventory and update review still work without them.
    return new Map();
  }
}
