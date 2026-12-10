import { request } from './api';

/** healthProblemView of internal/api/health_handlers.go. */
export interface HealthProblem {
  kind: string;
  severity: string;
  capability_id?: string;
  device_id?: string;
  plugin_id?: string;
  since: string;
  detail?: Record<string, unknown> | null;
}

/** healthView (problems: problem before warning, then oldest first). */
export interface HealthReport {
  status: string;
  checked_at: string | null;
  problems: HealthProblem[];
}

export async function loadHealth(): Promise<HealthReport> {
  return request<HealthReport>('GET', '/health');
}

/** A problem shape groupProblems works on (HealthProblem and the admin page's Problem). */
interface Groupable {
  kind: string;
  severity: string;
  capability_id?: string;
  device_id?: string;
  plugin_id?: string;
  since: string;
}

/** One list row: the first (oldest) problem of its group, how many problems it stands for and the problems themselves. */
export type GroupedProblem<T extends Groupable> = T & { count: number; members: T[] };

/** Only silent values (kind stale) of one device are combined; every other kind stays a line of its own. */
const GROUPED_KIND = 'stale';

/**
 * Combines stale warnings of the same device and plugin (one device whose
 * 34 values all stopped reporting is one line, not 34). Everything else
 * (problems, unavailable, device faults, low batteries, platform
 * problems ...) stays single, so nothing important hides in a group. The
 * order of the input (problem before warning, oldest first) is kept: a
 * group stands where its first problem stood, and its `since` is the
 * earliest. The API still delivers the single problems; only the display
 * groups them, and `members` keeps them for expanding the group.
 */
export function groupProblems<T extends Groupable>(problems: T[]): GroupedProblem<T>[] {
  const out: GroupedProblem<T>[] = [];
  const index = new Map<string, GroupedProblem<T>>();
  for (const p of problems) {
    if (!p.capability_id || p.kind !== GROUPED_KIND || p.severity !== 'warning') {
      out.push({ ...p, count: 1, members: [p] });
      continue;
    }
    const key = [p.device_id ?? '', p.plugin_id ?? ''].join('/');
    const g = index.get(key);
    if (!g) {
      const n = { ...p, count: 1, members: [p] };
      index.set(key, n);
      out.push(n);
      continue;
    }
    g.count++;
    g.members.push(p);
    if (Date.parse(p.since) < Date.parse(g.since)) g.since = p.since;
  }
  return out;
}

/** Number of distinct devices the problems concern (problems without a device are not counted). */
export function affectedDevices(problems: { device_id?: string }[]): number {
  return new Set(problems.map((p) => p.device_id).filter(Boolean)).size;
}
