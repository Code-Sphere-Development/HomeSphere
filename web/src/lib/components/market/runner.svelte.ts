import { t } from '$lib/i18n';
import { followMarketJob, jobFailed, marketError } from '$lib/market';

/** The words of a job step ("Wird geprüft"); an unknown step as it is. */
export function stepText(step: string): string {
  const key = `market.job.steps.${step}`;
  const s = t(key);
  return s === key ? step : s;
}

/**
 * Runs one marketplace job of a page at a time: starts it, follows it
 * until it ends (the step for a status line) and keeps a translated error.
 * The signal ends the following when the page goes.
 */
export class MarketRunner {
  busy = $state(false);
  step = $state('');
  error = $state('');

  constructor(
    private readonly signal: AbortSignal,
    private readonly pollMs = 1000
  ) {}

  /** Resolves to true when the job ended done, false on an error, a failed job or an abort. */
  async run(start: () => Promise<string>): Promise<boolean> {
    this.busy = true;
    this.error = '';
    this.step = 'download';
    try {
      const id = await start();
      const j = await followMarketJob(id, (u) => (this.step = u.step), this.pollMs, this.signal);
      if (!j) return false;
      if (jobFailed(j)) {
        this.error = t('market.job.failed', { error: j.error || stepText('failed') });
        return false;
      }
      return true;
    } catch (e) {
      if (!this.signal.aborted) this.error = marketError(e);
      return false;
    } finally {
      this.busy = false;
      this.step = '';
    }
  }
}
