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

/** One list row: the first (oldest) problem of its group, how many values it stands for and the problems themselves. */
export type GroupedProblem<T extends Groupable> = T & { count: number; members: T[] };

/**
 * Combines the problems of one device that have the same kind and severity
 * and the same plugin into one row: a device with two values that are both
 * unreachable is one "nicht erreichbar", one whose 34 values all stopped
 * reporting is one line, not 34. Problems without a capability (platform,
 * plugins, backups ...) stay single. The order of the input (problem before
 * warning, oldest first) is kept: a group stands where its first problem
 * stood, and its `since` is the earliest. A severity of its own keeps a low
 * battery (warning) and an empty one (problem) apart. The API still delivers
 * the single problems (notifications and automations work on those); only the
 * display groups them, and `members` keeps them for expanding the group
 * (one per value: `count`).
 */
export function groupProblems<T extends Groupable>(problems: T[]): GroupedProblem<T>[] {
  const out: GroupedProblem<T>[] = [];
  const index = new Map<string, GroupedProblem<T>>();
  for (const p of problems) {
    if (!p.capability_id) {
      out.push({ ...p, count: 1, members: [p] });
      continue;
    }
    const key = [p.kind, p.severity, p.device_id ?? '', p.plugin_id ?? ''].join('/');
    const g = index.get(key);
    if (!g) {
      const n = { ...p, count: 1, members: [p] };
      index.set(key, n);
      out.push(n);
      continue;
    }
    if (Date.parse(p.since) < Date.parse(g.since)) g.since = p.since;
    if (g.members.some((m) => m.capability_id === p.capability_id)) continue; // one value reporting the same kind twice (signal strength)
    g.count++;
    g.members.push(p);
  }
  return out;
}

/** The number of rows of the list: what the counters (chip, summary) show. */
export function problemRows(problems: Groupable[]): number {
  return groupProblems(problems).length;
}

const SEVERITY_RANK: Record<string, number> = { problem: 0, warning: 1 };

/**
 * The display order of problems, explicit (not whatever the core sent):
 * problems before warnings, then the oldest first; equal ones by their key.
 * A severity this version does not know sorts first: it must not hide below
 * the known ones.
 */
export function compareProblems(a: Groupable, b: Groupable): number {
  const rank = (p: Groupable) => (Object.hasOwn(SEVERITY_RANK, p.severity) ? SEVERITY_RANK[p.severity] : -1);
  const time = (p: Groupable) => {
    const n = Date.parse(p.since);
    return Number.isNaN(n) ? Infinity : n;
  };
  const key = (p: Groupable) => [p.kind, p.capability_id ?? '', p.device_id ?? '', p.plugin_id ?? ''].join('/');
  const ta = time(a);
  const tb = time(b);
  return rank(a) - rank(b) || (ta === tb ? 0 : ta < tb ? -1 : 1) || (key(a) < key(b) ? -1 : key(a) > key(b) ? 1 : 0);
}

/** Number of distinct devices the problems concern (problems without a device are not counted). */
export function affectedDevices(problems: { device_id?: string }[]): number {
  return new Set(problems.map((p) => p.device_id).filter(Boolean)).size;
}
