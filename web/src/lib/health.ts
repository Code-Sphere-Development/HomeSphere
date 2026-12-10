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

/** One list row: the first (oldest) problem of its group and how many problems it stands for. */
export type GroupedProblem<T extends Groupable> = T & { count: number };

/**
 * Combines device problems of the same kind, severity, device and plugin
 * (one device whose 34 values all stopped reporting is one line, not 34).
 * Problems without a capability (platform problems) stay single. The order
 * of the input (problem before warning, oldest first) is kept: a group
 * stands where its first problem stood, and its `since` is the earliest.
 * The API still delivers the single problems; only the display groups them.
 */
export function groupProblems<T extends Groupable>(problems: T[]): GroupedProblem<T>[] {
  const out: GroupedProblem<T>[] = [];
  const index = new Map<string, GroupedProblem<T>>();
  for (const p of problems) {
    if (!p.capability_id) {
      out.push({ ...p, count: 1 });
      continue;
    }
    const key = [p.kind, p.severity, p.device_id ?? '', p.plugin_id ?? ''].join('/');
    const g = index.get(key);
    if (!g) {
      const n = { ...p, count: 1 };
      index.set(key, n);
      out.push(n);
      continue;
    }
    g.count++;
    if (Date.parse(p.since) < Date.parse(g.since)) g.since = p.since;
  }
  return out;
}
