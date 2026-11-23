/** A new sandbox token is fetched this long before the current one expires. */
export const REFRESH_BEFORE_MS = 60_000;
/** Bounds of the refresh delay: never a tight loop, never past the token's 12 h. */
export const MIN_REFRESH_MS = 5 * 60_000;
export const MAX_REFRESH_MS = 12 * 3_600_000 - 60_000;

/** The parts of POST /sandbox/tokens that tell how long a token lives. */
export interface TokenLifetime {
  /** Seconds the token lives from now, by the core's clock. */
  expires_in?: number;
  expires_at?: string;
}

/**
 * How long to wait before fetching a new token. It is based on expires_in,
 * which does not depend on the client's clock (a clock running ahead of the
 * core's would make expires_at look past and refresh in a loop, pushing out
 * the tokens of the other frames). expires_at is only the fallback of an
 * older core. Clamped to [MIN_REFRESH_MS, MAX_REFRESH_MS].
 */
export function refreshDelay(tok: TokenLifetime, now = Date.now()): number {
  let lifetime = Number.NaN;
  if (typeof tok.expires_in === 'number' && Number.isFinite(tok.expires_in)) lifetime = tok.expires_in * 1000;
  else if (tok.expires_at) lifetime = Date.parse(tok.expires_at) - now;
  if (!Number.isFinite(lifetime)) return MAX_REFRESH_MS;
  return Math.min(MAX_REFRESH_MS, Math.max(MIN_REFRESH_MS, lifetime - REFRESH_BEFORE_MS));
}
