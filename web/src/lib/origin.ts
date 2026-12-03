import { t } from './i18n';
import type { MarketSource } from './market';

/**
 * Where an installed package came from, as the admin shows it: bundled with
 * the core, from the official marketplace source, from another (community)
 * source, from a GitHub repository (not checked), or uploaded/placed by hand.
 */
export type OriginKind = 'builtin' | 'official' | 'community' | 'github' | 'manual';

export interface Origin {
  kind: OriginKind;
  /** The source's name (community) or the repository (github). */
  detail: string;
}

/** What the plugin and widget views of the core say about their origin. */
export interface OriginInput {
  origin?: string;
  market_source?: string;
  github?: { repo: string };
}

/** The origin of a plugin or widget package (GitHub wins: its record is the truth), or of an app (`origin: 'market'`). */
export function originOf(p: OriginInput, sources: Pick<MarketSource, 'id' | 'name' | 'official'>[]): Origin {
  if (p.github) return { kind: 'github', detail: p.github.repo };
  switch (p.origin) {
    case 'bundled':
      return { kind: 'builtin', detail: '' };
    case 'market': {
      const s = sources.find((x) => x.id === p.market_source);
      return s?.official ? { kind: 'official', detail: s.name } : { kind: 'community', detail: s?.name || p.market_source || '' };
    }
    default:
      return { kind: 'manual', detail: '' };
  }
}

/** Everything but the bundled and official packages is not checked by HomeSphere. */
export const isUnofficial = (o: Origin) => o.kind !== 'builtin' && o.kind !== 'official';

/** The words of the badge. */
export function originText(o: Origin): string {
  switch (o.kind) {
    case 'community':
      return t('market.badge.community', { source: o.detail });
    case 'github':
      return t('market.badge.github', { repo: o.detail });
    default:
      return t(`market.badge.${o.kind}`);
  }
}

/** The note of an unofficial package (by kind of package); empty for bundled and official ones. */
export function originNote(o: Origin, type: 'plugin' | 'widget' | 'app'): string {
  return isUnofficial(o) ? t(`market.badge.note_${type}`) : '';
}

/** Sort order of the kinds: bundled, official, community, GitHub, manual. */
const KIND_ORDER: OriginKind[] = ['builtin', 'official', 'community', 'github', 'manual'];
export const originSortKey = (o: Origin): (string | number)[] => [KIND_ORDER.indexOf(o.kind), o.detail.toLocaleLowerCase()];
