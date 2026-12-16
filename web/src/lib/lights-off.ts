import { writable } from 'svelte/store';
import type { CapabilityState } from '$lib/devices';
import { t } from '$lib/i18n';
import { isActive } from '$lib/widgets/aggregate';
import type { BoundCapability } from '$lib/widgets/contract';

/**
 * "Lights off" for a set of lights (a room section of the Beleuchtung
 * dashboard, or all of them): which lights to switch off, sending the
 * commands without a storm, and the notice with "Undo".
 */

/** What a press would do right now. */
export interface LightsOffPlan {
  /** The lights to command: on, controllable, without confirmation or PIN, groups before their members. */
  send: BoundCapability[];
  /** Lights that are on but need a confirmation or a PIN: they are never switched together, so they are left alone. */
  gated: number;
}

const isLight = (b: BoundCapability) => b.cap.display_type === 'light';

/**
 * The lights of `bound` to switch off. Only capabilities shown as light that
 * are on, that the viewer may control (level control, command offered, not
 * unavailable) and that need neither a confirmation nor a PIN are sent. A
 * light group that is sent covers its members: a member listed on its own
 * is not sent again.
 */
export function planLightsOff(bound: BoundCapability[], stateOf: (capId: string) => CapabilityState | undefined): LightsOffPlan {
  const on = bound.filter((b) => {
    const s = isLight(b) ? stateOf(b.cap.id) : undefined;
    return s !== undefined && isActive('light', s);
  });
  const controllable = on.filter((b) => b.cap.level === 'control' && (b.cap.commands ?? []).includes('turn_off'));
  const gatedOf = (b: BoundCapability) => b.cap.security_relevant || b.cap.require_pin || b.cap.type === 'lock';
  const free = controllable.filter((b) => !gatedOf(b));
  const covered = new Set(free.flatMap((b) => b.cap.members ?? []));
  const seen = new Set<string>();
  const send = free.filter((b) => {
    if (covered.has(b.cap.id) || seen.has(b.cap.id)) return false;
    seen.add(b.cap.id);
    return true;
  });
  // Lights that are on but gated (a member that goes off with its sent group is not left over).
  const gated = new Set(controllable.filter((b) => gatedOf(b) && !covered.has(b.cap.id)).map((b) => b.cap.id));
  return { send, gated: gated.size };
}

/** How many commands run at the same time (30 lights are no storm). */
export const CONCURRENCY = 4;

export interface LightsOffResult {
  ok: string[];
  failed: number;
}

/** Sends `name` to every capability of `ids`, a few at a time; one failure never stops the rest. */
export async function sendAll(ids: string[], name: string, send: (capId: string, name: string) => Promise<void>): Promise<LightsOffResult> {
  const ok: string[] = [];
  let failed = 0;
  let next = 0;
  const worker = async () => {
    while (next < ids.length) {
      const id = ids[next++];
      try {
        await send(id, name);
        ok.push(id);
      } catch {
        failed++;
      }
    }
  };
  await Promise.all(Array.from({ length: Math.min(CONCURRENCY, ids.length) }, worker));
  return { ok: ids.filter((id) => ok.includes(id)), failed };
}

/** The notice after a press. */
export interface LightsOffNotice {
  text: string;
  /** Present while the lights can be switched back on. */
  undo?: () => void;
}

export const lightsOffNotice = writable<LightsOffNotice | null>(null);
export const NOTICE_MS = 8000;

let timer: ReturnType<typeof setTimeout> | undefined;

export function showNotice(n: LightsOffNotice | null, ms = NOTICE_MS) {
  clearTimeout(timer);
  lightsOffNotice.set(n);
  if (n) timer = setTimeout(() => lightsOffNotice.set(null), ms);
}

function summary(plan: LightsOffPlan, r: LightsOffResult): string {
  const total = r.ok.length + r.failed;
  let text: string;
  if (total === 0) text = '';
  else if (r.failed === 0) text = r.ok.length === 1 ? t('dashboard.lights_off.done_one') : t('dashboard.lights_off.done', { count: r.ok.length });
  else if (r.ok.length === 0) text = t('dashboard.lights_off.none', { failed: r.failed });
  else text = t('dashboard.lights_off.partial', { ok: r.ok.length, total, failed: r.failed });
  if (plan.gated > 0) {
    const g = plan.gated === 1 ? t('dashboard.lights_off.gated_one') : t('dashboard.lights_off.gated', { count: plan.gated });
    text = text ? `${text}. ${g}` : g;
  }
  return text;
}

/**
 * Switches off what `plan` names and announces the result. "Undo" (for
 * NOTICE_MS) switches exactly the lights that went off back on with
 * `turn_on`, the same command a tap on the tile sends; the device brings
 * back its own brightness and colour.
 */
export async function runLightsOff(plan: LightsOffPlan, send: (capId: string, name: string) => Promise<void>): Promise<LightsOffResult> {
  const result = await sendAll(
    plan.send.map((b) => b.cap.id),
    'turn_off',
    send
  );
  const text = summary(plan, result);
  const undo =
    result.ok.length > 0
      ? async () => {
          showNotice(null);
          const back = await sendAll(result.ok, 'turn_on', send);
          const msg =
            back.failed === 0
              ? back.ok.length === 1
                ? t('dashboard.lights_off.undone_one')
                : t('dashboard.lights_off.undone', { count: back.ok.length })
              : t('dashboard.lights_off.undo_failed', { failed: back.failed });
          showNotice({ text: msg }, 4000);
        }
      : undefined;
  if (text) showNotice({ text, undo });
  return result;
}
