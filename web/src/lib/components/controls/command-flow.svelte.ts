import { ApiError } from '$lib/api';
import { sendCommand, type Capability } from '$lib/devices';
import { errorMessage } from '$lib/errors';
import { t } from '$lib/i18n';
import type { CapState as WsCapState } from '$lib/ws';

/** How a run() ended: sent, cancelled by the user, refused locally (not allowed now) or failed. */
export type CommandOutcome = 'sent' | 'cancelled' | 'refused' | 'failed';

export interface CommandRequest {
  name: string;
  args: Record<string, unknown>;
  confirm: boolean;
}

type Req = CommandRequest & { done: (o: CommandOutcome) => void };

/**
 * The command path of one capability (used by CapabilityControl and the
 * widget host): confirmation for security relevant capabilities (and locks,
 * which never act on a plain tap), PIN, errors, skipped group members and
 * the local "wird geschaltet…" until a newer state arrives. The dialogs are
 * rendered by CommandDialogs from confirmReq / pinReq.
 */
export class CommandFlow {
  busy = $state(false);
  confirmReq = $state.raw<Req | null>(null);
  pinReq = $state.raw<Req | null>(null);
  pinError = $state('');
  error = $state('');
  notice = $state('');
  /** The state seen when a command was answered "pending"; pending holds while it is unchanged. */
  #mark = $state.raw<{ live: WsCapState | undefined; state: unknown } | null>(null);
  /** dispose() was called: no dialog is opened any more. */
  #disposed = false;

  constructor(
    private readonly cap: () => Capability,
    private readonly live: () => WsCapState | undefined,
    /** No commands possible now (read-only, view level, unavailable). */
    private readonly blocked: () => boolean
  ) {}

  /** A command was accepted and no newer state arrived since. */
  get pending(): boolean {
    const m = this.#mark;
    return m !== null && m.live === this.live() && m.state === this.cap().state;
  }

  private needsConfirm(c: Capability): boolean {
    return c.security_relevant || c.type === 'lock';
  }

  /**
   * Runs a command; confirmed = the user already confirmed (completed slider).
   * Resolves when it was sent, cancelled, refused or failed (never rejects).
   */
  run(name: string, args: Record<string, unknown> = {}, confirmed = false): Promise<CommandOutcome> {
    const c = this.cap();
    if (this.blocked() || this.busy || !(c.commands ?? []).includes(name)) return Promise.resolve('refused');
    this.error = '';
    this.notice = '';
    // A dialog still open belongs to an earlier run(): it ends as cancelled,
    // or the caller awaiting it would wait forever.
    this.settleOpen();
    return new Promise((done) => {
      const req: Req = { name, args, confirm: c.security_relevant && confirmed, done };
      if (this.needsConfirm(c) && !confirmed) this.confirmReq = req;
      else if (c.require_pin) this.askPin(req);
      else void this.send(req);
    });
  }

  /**
   * Settles the open confirmation and PIN requests as cancelled (a PIN
   * request whose send is running is settled by send()).
   */
  private settleOpen() {
    const confirmReq = this.confirmReq;
    const pinReq = this.busy ? null : this.pinReq;
    this.confirmReq = null;
    if (pinReq) this.pinReq = null;
    confirmReq?.done('cancelled');
    pinReq?.done('cancelled');
  }

  /**
   * Ends the flow (its tile goes away): open requests are settled as
   * cancelled, and a running send opens no dialog afterwards.
   */
  dispose() {
    this.#disposed = true;
    this.settleOpen();
  }

  private askPin(req: Req) {
    this.pinError = '';
    this.pinReq = req;
  }

  private async send(req: Req, pin?: string) {
    this.busy = true;
    // A state that arrives while the request runs (WebSocket or a reload)
    // is newer than the answer: then the local guess must not be set.
    const liveBefore = this.live();
    const stateBefore = this.cap().state;
    try {
      const res = await sendCommand(this.cap().id, req.name, req.args, { confirm: req.confirm, pin });
      this.pinReq = null;
      const unchanged = this.live() === liveBefore && this.cap().state === stateBefore;
      this.#mark = res.pending && unchanged ? { live: liveBefore, state: stateBefore } : null;
      const n = res.skipped.length;
      if (n > 0) this.notice = t(n === 1 ? 'controls.skipped_one' : 'controls.skipped', { count: n });
      req.done('sent');
    } catch (e) {
      const code = e instanceof ApiError ? e.code : '';
      if (this.#disposed && (code === 'confirmation_required' || code === 'pin_invalid')) {
        this.pinReq = null;
        req.done('cancelled');
      } else if (code === 'confirmation_required') {
        // The core treats it as security relevant: ask, then send again.
        this.pinReq = null;
        this.confirmReq = { ...req, confirm: false };
      } else if (code === 'pin_invalid') {
        this.pinError = t('controls.pin_invalid');
        this.pinReq = req;
      } else {
        this.pinReq = null;
        this.error = errorMessage(e);
        req.done('failed');
      }
    } finally {
      this.busy = false;
    }
  }

  confirm() {
    const r = this.confirmReq;
    this.confirmReq = null;
    if (!r) return;
    const req = { ...r, confirm: true };
    if (this.cap().require_pin) this.askPin(req);
    else void this.send(req);
  }

  cancelConfirm() {
    this.confirmReq?.done('cancelled');
    this.confirmReq = null;
  }

  submitPin(pin: string) {
    if (this.pinReq) void this.send(this.pinReq, pin);
  }

  cancelPin() {
    this.pinReq?.done('cancelled');
    this.pinReq = null;
  }
}
