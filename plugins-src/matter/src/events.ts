// Switch cluster events -> unified button events (press, double_press,
// triple_press, long_press, long_release). Pure: the controller feeds every
// Matter event of a Switch cluster in, together with whether the endpoint
// supports MultiPress, and reports what comes out.
import { EventDoublePress, EventLongPress, EventLongRelease, EventPress, EventTriplePress } from "@smarthome/plugin-sdk";

/** One Matter event as the controller sees it. */
export interface SwitchEvent {
  /** Event name as matter.js spells it (initialPress, multiPressComplete, …). */
  name: string;
  payload?: Record<string, unknown>;
  /** The Matter event number (monotonic per node). */
  number: bigint | number;
}

/** A button event to report: the state {event, seq} of the event capability. */
export interface ButtonEvent {
  event: string;
  seq: number;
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
export class SwitchEventTranslator {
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

  translate(e: SwitchEvent): ButtonEvent | undefined {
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
