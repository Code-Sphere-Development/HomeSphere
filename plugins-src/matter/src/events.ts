// Matter cluster events -> the states of event capabilities. Switch events
// become unified button events (press, double_press, triple_press,
// long_press, long_release); DoorLock events become lock events (locked,
// unlocked, jammed, …). Pure: the controller feeds every Matter event of
// these clusters in and reports what comes out.
import { EventDoublePress, EventLongPress, EventLongRelease, EventPress, EventTriplePress } from "@smarthome/plugin-sdk";

/** One Matter event as the controller sees it. */
export interface MatterEvent {
  /** The cluster that sent it. */
  cluster: "switch" | "doorLock";
  /** Event name as matter.js spells it (initialPress, multiPressComplete, …). */
  name: string;
  payload?: Record<string, unknown>;
  /** The Matter event number (monotonic per node). */
  number: bigint | number;
}

/** An event to report: the state {event, seq, …} of the event capability. */
export interface ButtonEvent {
  event: string;
  seq: number;
  /** Lock events: how the lock was operated (keypad, remote, manual, …). */
  source?: string;
  /** Wheel events: the detents turned since the last report. */
  steps?: number;
}

/** Translates the events of one endpoint into event capability states. */
export interface EventTranslator {
  /** The highest event number seen so far. */
  readonly lastNumber: bigint;
  translate(e: MatterEvent): ButtonEvent | undefined;
}

/** Event names the event capability of a switch endpoint can report, from its Switch features. */
export function buttonEvents(features: Record<string, unknown> | undefined): string[] {
  const f = features ?? {};
  const out = [EventPress];
  if (f.momentarySwitchMultiPress) out.push(EventDoublePress, EventTriplePress);
  if (f.momentarySwitchLongPress) out.push(EventLongPress, EventLongRelease);
  return out;
}

function pressEvent(count: number): string | undefined {
  if (count <= 0) return undefined;
  if (count === 1) return EventPress;
  if (count === 2) return EventDoublePress;
  return EventTriplePress;
}

/**
 * Translates the events of one switch endpoint. Events with a number at or
 * below the last one seen are dropped (a resubscription may repeat them).
 * With MultiPress a lone InitialPress is not reported: the MultiPressComplete
 * that follows says how often the button was pressed.
 */
export class SwitchEventTranslator implements EventTranslator {
  private last: bigint;

  /** lastNumber: the highest event number already reported (from storage), or -1. */
  constructor(
    private multiPress: boolean,
    lastNumber: bigint | number = -1n,
  ) {
    this.last = BigInt(lastNumber);
  }

  /** The highest event number seen so far. */
  get lastNumber(): bigint {
    return this.last;
  }

  setMultiPress(v: boolean): void {
    this.multiPress = v;
  }

  translate(e: MatterEvent): ButtonEvent | undefined {
    const n = BigInt(e.number);
    if (n <= this.last) return undefined;
    this.last = n;
    let name: string | undefined;
    switch (e.name) {
      case "initialPress":
        if (!this.multiPress) name = EventPress;
        break;
      case "multiPressComplete": {
        const count = Number(e.payload?.totalNumberOfPressesCounted ?? 0);
        name = pressEvent(count);
        break;
      }
      case "longPress":
        name = EventLongPress;
        break;
      case "longRelease":
        name = EventLongRelease;
        break;
      // shortRelease, multiPressOngoing, switchLatched: nothing to report
    }
    return name === undefined ? undefined : { event: name, seq: Number(n) };
  }
}

/** Event names of a lock's event capability. */
export const lockEvents = ["locked", "unlocked", "unlatched", "jammed", "forced_open", "wrong_code_limit", "tampered", "operation_error"];

// LockOperationType 0 lock, 1 unlock, 4 unlatch (2/3: non-access and forced
// user events, not reported).
const lockOperations: Record<number, string> = { 0: "locked", 1: "unlocked", 4: "unlatched" };
// AlarmCode: 0 jammed, 4 wrong code entry limit, 5 front escutcheon removed,
// 6 door forced open (1 factory reset, 3 radio power cycled, 7 ajar, 8 forced
// user: not reported; the door state shows ajar).
const lockAlarms: Record<number, string> = { 0: "jammed", 4: "wrong_code_limit", 5: "tampered", 6: "forced_open" };
// OperationSource enum.
const lockSources = ["unspecified", "manual", "proprietary_remote", "keypad", "auto", "button", "schedule", "remote", "rfid", "biometric", "aliro"];

/** Translates the DoorLock events of one lock endpoint; repeated event numbers are dropped. */
export class LockEventTranslator implements EventTranslator {
  private last: bigint;

  constructor(lastNumber: bigint | number = -1n) {
    this.last = BigInt(lastNumber);
  }

  get lastNumber(): bigint {
    return this.last;
  }

  translate(e: MatterEvent): ButtonEvent | undefined {
    const n = BigInt(e.number);
    if (n <= this.last) return undefined;
    this.last = n;
    const p = e.payload ?? {};
    let name: string | undefined;
    switch (e.name) {
      case "lockOperation":
        name = lockOperations[Number(p.lockOperationType)];
        break;
      case "doorLockAlarm":
        name = lockAlarms[Number(p.alarmCode)];
        break;
      case "lockOperationError":
        name = "operation_error";
        break;
    }
    if (name === undefined) return undefined;
    const out: ButtonEvent = { event: name, seq: Number(n) };
    const src = lockSources[Number(p.operationSource)];
    if (e.name !== "doorLockAlarm" && src !== undefined) out.source = src;
    return out;
  }
}

/** Events of a scroll wheel endpoint (one per direction). */
export const EventRotateCW = "rotate_cw";
export const EventRotateCCW = "rotate_ccw";

/**
 * Translates a scroll wheel endpoint: each detent is a press of a
 * MultiPress switch. Every press is reported at once with the detents since
 * the last report, so dimming follows the wheel; MultiPressComplete only
 * reports detents the ongoing events missed.
 */
export class RotaryEventTranslator implements EventTranslator {
  private last: bigint;
  private counted = 0;

  constructor(
    private readonly event: string,
    lastNumber: bigint | number = -1n,
  ) {
    this.last = BigInt(lastNumber);
  }

  get lastNumber(): bigint {
    return this.last;
  }

  translate(e: MatterEvent): ButtonEvent | undefined {
    const n = BigInt(e.number);
    if (n <= this.last) return undefined;
    this.last = n;
    const p = e.payload ?? {};
    let total: number;
    switch (e.name) {
      case "initialPress":
        this.counted = 0;
        total = 1;
        break;
      case "multiPressOngoing":
        total = Number(p.currentNumberOfPressesCounted ?? 0);
        break;
      case "multiPressComplete":
        total = Number(p.totalNumberOfPressesCounted ?? 0);
        break;
      default:
        return undefined;
    }
    const steps = total - this.counted;
    if (e.name === "multiPressComplete") this.counted = 0;
    else if (steps > 0) this.counted = total;
    if (!(steps > 0)) return undefined;
    return { event: this.event, seq: Number(n), steps };
  }
}
