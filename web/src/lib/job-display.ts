import { jobTarget, type Container, type Job } from '#lib/api.ts';

export function jobDisplayName(job: Job, workload?: Container, host?: string): string {
  if (job.action === 'self-update') return host || 'DockPulse agent';
  const target = jobTarget(job);
  if (job.target_key.startsWith(`${job.agent_id}:stack:`)) return `Stack: ${target}`;
  return (
    workload?.name ||
    (/^[a-f\d]{12,64}$/i.test(target) ? 'Workload no longer in inventory' : target) ||
    'Workload'
  );
}
