/** The one pending confirmation of a page (see ConfirmHost). */
export interface Pending {
  message: string;
  label?: string;
  run: () => Promise<void> | void;
}

export class Confirmer {
  current = $state<Pending | null>(null);

  ask(message: string, run: () => Promise<void> | void, label?: string): void {
    this.current = { message, run, label };
  }

  cancel(): void {
    this.current = null;
  }

  async accept(): Promise<void> {
    const p = this.current;
    this.current = null;
    if (p) await p.run();
  }
}
