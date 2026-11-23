import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { beforeEach, describe, expect, it } from 'vitest';
import { locale, t } from '$lib/i18n';
import { describeRule } from './describe';
import { addDays, daysBetween, invalidField, isDate, next, normalizeRule, occurrences, upcoming, weekdayOffset, type Rule } from './index';

const dir = join(__dirname, 'fixtures');
const fixtures = readdirSync(dir).filter((f) => f.endsWith('.json')).sort();

interface Fixture {
  name: string;
  rule: Rule;
  next: { due: string; done_on: string; today: string; next: string; skipped: string[] }[];
  occurrences: { first: string; from: string; to: string; dates: string[] }[];
}

describe('recurrence: parity with the Go fixtures', () => {
  it('finds fixtures', () => expect(fixtures.length).toBeGreaterThan(0));
  for (const f of fixtures) {
    it(f, () => {
      const fx: Fixture = JSON.parse(readFileSync(join(dir, f), 'utf8'));
      expect(invalidField(fx.rule)).toBe('');
      for (const c of fx.next) {
        expect(next(fx.rule, c.due, c.done_on, c.today), `${c.due} ${c.today}`).toEqual({ next: c.next, skipped: c.skipped });
      }
      for (const c of fx.occurrences) {
        expect(occurrences(fx.rule, c.first, c.from, c.to), `${c.first} ${c.from}`).toEqual(c.dates);
      }
    });
  }
});

describe('dates', () => {
  it('adds days across months, years and the DST change', () => {
    expect(addDays('2026-10-24', 2)).toBe('2026-10-26');
    expect(addDays('2026-12-31', 1)).toBe('2027-01-01');
    expect(addDays('2028-03-01', -1)).toBe('2028-02-29');
    expect(daysBetween('2026-11-20', '2026-11-23')).toBe(3);
    expect(weekdayOffset('2026-11-23')).toBe(0); // Monday
    expect(weekdayOffset('2026-11-29')).toBe(6);
  });
  it('accepts only existing dates', () => {
    expect(isDate('2028-02-29')).toBe(true);
    expect(isDate('2027-02-29')).toBe(false);
    expect(isDate('2027-2-1')).toBe(false);
  });
});

describe('upcoming', () => {
  it('lists the next planned dates of a fixed rule', () => {
    const r: Rule = { freq: 'weekly', interval: 1, weekdays: ['mo', 'th'], mode: 'fixed' };
    expect(upcoming(r, '2026-11-23', 3)).toEqual(['2026-11-23', '2026-11-26', '2026-11-30']);
  });
  it('counts after_done from each due day', () => {
    const r: Rule = { freq: 'monthly', interval: 1, mode: 'after_done' };
    expect(upcoming(r, '2026-01-31', 3)).toEqual(['2026-01-31', '2026-02-28', '2026-03-28']);
  });
});

describe('validation and normalisation', () => {
  it('names the invalid field like the core', () => {
    expect(invalidField({ freq: 'weekly', interval: 1, weekdays: [], mode: 'fixed' })).toBe('recurrence.weekdays');
    expect(invalidField({ freq: 'daily', interval: 0, mode: 'fixed' })).toBe('recurrence.interval');
    expect(invalidField({ freq: 'daily', interval: 366, mode: 'fixed' })).toBe('recurrence.interval');
    expect(invalidField({ freq: 'yearly', interval: 1, month: 2, monthday: 30, mode: 'fixed' })).toBe('recurrence.monthday');
    expect(invalidField({ freq: 'yearly', interval: 1, month: 2, monthday: 29, mode: 'fixed' })).toBe('');
    expect(invalidField({ freq: 'daily', interval: 1, weekdays: ['mo'], mode: 'fixed' })).toBe('recurrence.weekdays');
  });
  it('keeps only the fields of the frequency and mode, weekdays in week order', () => {
    expect(normalizeRule({ freq: 'weekly', interval: 2, weekdays: ['th', 'mo'], monthday: 5, month: 3, mode: 'fixed' })).toEqual({
      freq: 'weekly',
      interval: 2,
      weekdays: ['mo', 'th'],
      mode: 'fixed'
    });
    expect(normalizeRule({ freq: 'monthly', interval: 1, weekdays: ['mo'], monthday: 5, mode: 'after_done' })).toEqual({
      freq: 'monthly',
      interval: 1,
      mode: 'after_done'
    });
  });
});

describe('describeRule', () => {
  beforeEach(() => locale.set('de'));
  const d = (r: Rule, l: 'de' | 'en' = 'de') => {
    locale.set(l);
    return describeRule(r, t, l);
  };
  it('writes German sentences', () => {
    expect(d({ freq: 'weekly', interval: 1, weekdays: ['th', 'mo'], mode: 'fixed' })).toBe('Jede Woche Mo und Do');
    expect(d({ freq: 'weekly', interval: 2, weekdays: ['mo', 'we', 'fr'], mode: 'fixed' })).toBe('Alle 2 Wochen Mo, Mi und Fr');
    expect(d({ freq: 'daily', interval: 3, mode: 'after_done' })).toBe('Alle 3 Tage nach Erledigung');
    expect(d({ freq: 'daily', interval: 1, mode: 'fixed' })).toBe('Jeden Tag');
    expect(d({ freq: 'monthly', interval: 1, monthday: 31, mode: 'fixed' })).toBe('Jeden Monat am 31. (in kürzeren Monaten am Monatsletzten)');
    expect(d({ freq: 'yearly', interval: 1, month: 2, monthday: 29, mode: 'fixed' })).toBe('Jedes Jahr am 29. Februar');
  });
  it('writes English sentences', () => {
    expect(d({ freq: 'weekly', interval: 1, weekdays: ['mo', 'th'], mode: 'fixed' }, 'en')).toBe('Every week on Mon and Thu');
    expect(d({ freq: 'daily', interval: 3, mode: 'after_done' }, 'en')).toBe('Every 3 days after completion');
    expect(d({ freq: 'monthly', interval: 3, monthday: 15, mode: 'fixed' }, 'en')).toBe('Every 3 months on day 15');
  });
});
