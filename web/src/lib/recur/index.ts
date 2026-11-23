/**
 * The recurrence rules of tasks (spec §5): a port of Next and Occurrences
 * of internal/tasks/recur.go for the preview of the rule editor. Both are
 * tested against the same fixtures (./fixtures), so the preview shows what
 * the core will do. Dates are civil dates "YYYY-MM-DD" without time zone.
 */

export type Freq = 'daily' | 'weekly' | 'monthly' | 'yearly';
export type Mode = 'fixed' | 'after_done';
export type Weekday = 'mo' | 'tu' | 'we' | 'th' | 'fr' | 'sa' | 'su';

/** The JSON of a rule (tasks.Rule). Weekdays only weekly fixed, monthday monthly/yearly fixed, month yearly fixed. */
export interface Rule {
  freq: Freq;
  interval: number;
  weekdays?: Weekday[];
  monthday?: number;
  month?: number;
  mode: Mode;
}

/** Weekday codes from Monday on (their index is the offset after Monday). */
export const WEEKDAYS: Weekday[] = ['mo', 'tu', 'we', 'th', 'fr', 'sa', 'su'];
export const FREQS: Freq[] = ['daily', 'weekly', 'monthly', 'yearly'];

export const MAX_INTERVAL = 365;
const MAX_SKIPPED = 50;
const MAX_STEPS = 100000;
const DAY_MS = 86400000;

interface Civil {
  y: number;
  m: number; // 1-12
  d: number;
}

function parse(s: string): Civil {
  const [y, m, d] = s.split('-').map(Number);
  return { y, m, d };
}

const pad = (n: number, w = 2) => String(n).padStart(w, '0');
const format = (c: Civil) => `${pad(c.y, 4)}-${pad(c.m)}-${pad(c.d)}`;

/** Days since 1970-01-01 (UTC midnights: no DST). */
const dayNumber = (c: Civil) => Math.round(Date.UTC(c.y, c.m - 1, c.d) / DAY_MS);

function fromDayNumber(n: number): Civil {
  const t = new Date(n * DAY_MS);
  return { y: t.getUTCFullYear(), m: t.getUTCMonth() + 1, d: t.getUTCDate() };
}

/** Whether s is an existing date YYYY-MM-DD. */
export function isDate(s: string): boolean {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(s)) return false;
  return format(fromDayNumber(dayNumber(parse(s)))) === s;
}

/** s plus n days (n may be negative). */
export function addDays(s: string, n: number): string {
  return format(fromDayNumber(dayNumber(parse(s)) + n));
}

/** Days from a to b (negative if b is earlier). */
export function daysBetween(a: string, b: string): number {
  return dayNumber(parse(b)) - dayNumber(parse(a));
}

/** Offset of the weekday of s after Monday (0 = Monday … 6 = Sunday). */
export function weekdayOffset(s: string): number {
  return (new Date(dayNumber(parse(s)) * DAY_MS).getUTCDay() + 6) % 7;
}

/** The local date of t in the browser's time zone. */
export function localDate(t: Date = new Date()): string {
  return format({ y: t.getFullYear(), m: t.getMonth() + 1, d: t.getDate() });
}

const daysIn = (y: number, m: number) => new Date(Date.UTC(y, m, 0)).getUTCDate();

/** Day d of the month, or its last day if the month is shorter. */
function clamped(y: number, m: number, d: number): Civil {
  return { y, m, d: Math.min(d, daysIn(y, m)) };
}

const monthIndex = (c: Civil) => c.y * 12 + c.m - 1;
const monthAt = (i: number) => ({ y: Math.trunc(i / 12), m: (i % 12) + 1 });

/** d plus the interval (after_done); a missing day takes the month's last day. */
function advance(r: Rule, s: string): string {
  const c = parse(s);
  switch (r.freq) {
    case 'weekly':
      return addDays(s, 7 * r.interval);
    case 'monthly': {
      const { y, m } = monthAt(monthIndex(c) + r.interval);
      return format(clamped(y, m, c.d));
    }
    case 'yearly':
      return format(clamped(c.y + r.interval, c.m, c.d));
    default:
      return addDays(s, r.interval);
  }
}

/**
 * Calls fn with each planned date of the fixed rule, for the series
 * starting at anchor, that lies after both anchor and after, ascending,
 * until fn returns false (Rule.forEachAfter).
 */
function forEachAfter(r: Rule, anchor: string, after: string, fn: (d: string) => boolean): void {
  const a = parse(anchor);
  const an = dayNumber(a);
  const af = dayNumber(parse(after));
  const ok = (n: number) => n > af && n > an;
  const visit = (c: Civil) => {
    const n = dayNumber(c);
    return !ok(n) || fn(format(c));
  };
  switch (r.freq) {
    case 'daily': {
      for (let k = Math.max(0, Math.trunc((af - an) / r.interval)), steps = 0; steps < MAX_STEPS; k++, steps++) {
        if (!visit(fromDayNumber(an + k * r.interval))) return;
      }
      return;
    }
    case 'weekly': {
      const offs = (r.weekdays ?? []).map((w) => WEEKDAYS.indexOf(w)).sort((x, y) => x - y);
      const monday = an - weekdayOffset(anchor);
      for (let k = Math.max(0, Math.trunc(Math.trunc((af - monday) / 7) / r.interval)), steps = 0; steps < MAX_STEPS; k++, steps++) {
        const week = monday + 7 * k * r.interval;
        for (const o of offs) {
          if (!visit(fromDayNumber(week + o))) return;
        }
      }
      return;
    }
    case 'monthly': {
      const base = monthIndex(a);
      for (let k = Math.max(0, Math.trunc((monthIndex(parse(after)) - base) / r.interval)), steps = 0; steps < MAX_STEPS; k++, steps++) {
        const { y, m } = monthAt(base + k * r.interval);
        if (!visit(clamped(y, m, r.monthday ?? 1))) return;
      }
      return;
    }
    case 'yearly': {
      for (let k = Math.max(0, Math.trunc((parse(after).y - a.y) / r.interval)), steps = 0; steps < MAX_STEPS; k++, steps++) {
        if (!visit(clamped(a.y + k * r.interval, r.month ?? 1, r.monthday ?? 1))) return;
      }
    }
  }
}

/**
 * The due date after completing a task due on due on the day doneOn
 * (tasks.Next): a fixed rule jumps to its first planned date after today
 * (and after due); the planned dates passed over before today are skipped
 * (the latest 50). after_done counts the interval from doneOn.
 */
export function next(r: Rule, due: string, doneOn: string, today: string): { next: string; skipped: string[] } {
  if (r.mode === 'after_done') return { next: advance(r, doneOn), skipped: [] };
  const after = today > due ? today : due;
  let result = '';
  const skipped: string[] = [];
  forEachAfter(r, due, due, (d) => {
    if (d > after) {
      result = d;
      return false;
    }
    if (d >= today) return true; // the date on today is the one just done
    if (skipped.length === MAX_SKIPPED) skipped.shift();
    skipped.push(d);
    return true;
  });
  return { next: result, skipped };
}

/**
 * The planned dates in [from, to] of a series starting at first
 * (tasks.Occurrences); an after_done rule has only first.
 */
export function occurrences(r: Rule, first: string, from: string, to: string): string[] {
  const out: string[] = [];
  if (first >= from && first <= to) out.push(first);
  if (r.mode !== 'fixed') return out;
  const start = addDays(from, -1) < first ? first : addDays(from, -1);
  forEachAfter(r, first, start, (d) => {
    if (d > to) return false;
    out.push(d);
    return true;
  });
  return out;
}

/**
 * The first n due dates of a series starting at first, for the preview:
 * planned dates of a fixed rule; for after_done the dates when each one is
 * done on its due day.
 */
export function upcoming(r: Rule, first: string, n: number): string[] {
  const out = [first];
  if (r.mode === 'after_done') {
    while (out.length < n) out.push(advance(r, out[out.length - 1]));
    return out;
  }
  if (out.length < n) {
    forEachAfter(r, first, first, (d) => {
      out.push(d);
      return out.length < n;
    });
  }
  return out;
}

/** The invalid field of a rule ("recurrence.interval", …) as the core names it, or '' (tasks.Rule.Validate). */
export function invalidField(r: Rule): string {
  if (!Number.isInteger(r.interval) || r.interval < 1 || r.interval > MAX_INTERVAL) return 'recurrence.interval';
  if (r.mode !== 'fixed' && r.mode !== 'after_done') return 'recurrence.mode';
  const fixed = r.mode === 'fixed';
  const wd = r.weekdays ?? [];
  switch (r.freq) {
    case 'daily':
      break;
    case 'weekly':
      if (fixed && wd.length === 0) return 'recurrence.weekdays';
      if (new Set(wd).size !== wd.length || wd.some((w) => !WEEKDAYS.includes(w))) return 'recurrence.weekdays';
      break;
    case 'monthly':
      if (fixed && !(Number.isInteger(r.monthday) && r.monthday! >= 1 && r.monthday! <= 31)) return 'recurrence.monthday';
      break;
    case 'yearly':
      if (fixed && !(Number.isInteger(r.month) && r.month! >= 1 && r.month! <= 12)) return 'recurrence.month';
      // Feb 29 is allowed (Feb 28 in other years).
      if (fixed && !(Number.isInteger(r.monthday) && r.monthday! >= 1 && r.monthday! <= daysIn(2024, r.month!))) return 'recurrence.monthday';
      break;
    default:
      return 'recurrence.freq';
  }
  if (wd.length > 0 && (r.freq !== 'weekly' || !fixed)) return 'recurrence.weekdays';
  if (r.monthday && ((r.freq !== 'monthly' && r.freq !== 'yearly') || !fixed)) return 'recurrence.monthday';
  if (r.month && (r.freq !== 'yearly' || !fixed)) return 'recurrence.month';
  return '';
}

/**
 * The rule as the core expects it: only the fields its frequency and mode
 * use (an editor keeps the others while the user switches back and forth).
 */
export function normalizeRule(r: Rule): Rule {
  const out: Rule = { freq: r.freq, interval: r.interval, mode: r.mode };
  if (r.mode === 'fixed') {
    if (r.freq === 'weekly') out.weekdays = WEEKDAYS.filter((w) => r.weekdays?.includes(w));
    if (r.freq === 'monthly' || r.freq === 'yearly') out.monthday = r.monthday;
    if (r.freq === 'yearly') out.month = r.month;
  }
  return out;
}
