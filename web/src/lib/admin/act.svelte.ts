import { errorMessage } from '$lib/errors';

/** Runs an action of a page: busy flag, translated error, success result. */
export class Act {
  busy = $state(false);
  error = $state('');

  private readonly message: (e: unknown) => string;

  /** message: how an error reads (default errorMessage). */
  constructor(message: (e: unknown) => string = errorMessage) {
    this.message = message;
  }

  async run(fn: () => Promise<unknown>): Promise<boolean> {
    this.busy = true;
    this.error = '';
    try {
      await fn();
      return true;
    } catch (e) {
      this.error = this.message(e);
      return false;
    } finally {
      this.busy = false;
    }
  }
}
