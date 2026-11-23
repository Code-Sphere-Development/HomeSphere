import { WEEKDAYS, type Rule } from './index';

type Tr = (key: string, params?: Record<string, string | number>) => string;

/** "Mo, Di und Do": the items joined, the last with "und"/"and". */
function joinList(items: string[], t: Tr): string {
  if (items.length <= 1) return items.join('');
  return `${items.slice(0, -1).join(', ')} ${t('tasks.rule.and')} ${items[items.length - 1]}`;
}

/** The name of month m (1-12) in the locale. */
export function monthName(m: number, locale: string): string {
  return new Intl.DateTimeFormat(locale, { month: 'long', timeZone: 'UTC' }).format(new Date(Date.UTC(2024, m - 1, 1)));
}

/**
 * A rule as a sentence ("Jede Woche Mo und Do", "Alle 3 Tage nach
 * Erledigung"). One and several units have their own texts
 * (tasks.rule.<freq>_one / _other, …_after_one / _after_other).
 */
export function describeRule(r: Rule, t: Tr, locale: string): string {
  const n = r.interval;
  const count = n === 1 ? 'one' : 'other';
  if (r.mode === 'after_done') return t(`tasks.rule.${r.freq}_after_${count}`, { n });
  switch (r.freq) {
    case 'weekly': {
      const days = joinList(
        WEEKDAYS.filter((w) => r.weekdays?.includes(w)).map((w) => t(`tasks.weekday_short.${w}`)),
        t
      );
      return t(`tasks.rule.weekly_${count}`, { n, days });
    }
    case 'monthly': {
      const text = t(`tasks.rule.monthly_${count}`, { n, day: r.monthday ?? 1 });
      return (r.monthday ?? 1) > 28 ? `${text} ${t('tasks.rule.month_end')}` : text;
    }
    case 'yearly':
      return t(`tasks.rule.yearly_${count}`, { n, day: r.monthday ?? 1, month: monthName(r.month ?? 1, locale) });
    default:
      return t(`tasks.rule.daily_${count}`, { n });
  }
}
