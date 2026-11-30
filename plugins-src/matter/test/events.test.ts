import { describe, expect, test } from "vitest";
import { buttonEvents, LockEventTranslator, RotaryEventTranslator, SwitchEventTranslator } from "../src/events.js";

describe("SwitchEventTranslator", () => {
  test("MultiPressComplete(2) is double_press", () => {
    const t = new SwitchEventTranslator(true);
    expect(t.translate({ cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 9 })).toEqual({ event: "double_press", seq: 9 });
  });

  test("InitialPress followed by MultiPressComplete(1) is exactly one press", () => {
    const t = new SwitchEventTranslator(true);
    const out = [
      t.translate({ cluster: "switch", name: "initialPress", payload: { newPosition: 1 }, number: 10 }),
      t.translate({ cluster: "switch", name: "shortRelease", payload: { previousPosition: 1 }, number: 11 }),
      t.translate({ cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 1 }, number: 12 }),
    ].filter((e) => e !== undefined);
    expect(out).toEqual([{ event: "press", seq: 12 }]);
  });

  test("MultiPress twice: two events with increasing seq", () => {
    const t = new SwitchEventTranslator(true);
    const seq = [4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15];
    const names = ["initialPress", "shortRelease", "initialPress", "multiPressOngoing", "shortRelease", "multiPressComplete"];
    const out = seq
      .map((n, i) =>
        t.translate({ cluster: "switch", name: names[i % 6]!, payload: names[i % 6] === "multiPressComplete" ? { totalNumberOfPressesCounted: 2 } : {}, number: n }),
      )
      .filter((e) => e !== undefined);
    expect(out).toEqual([
      { event: "double_press", seq: 9 },
      { event: "double_press", seq: 15 },
    ]);
  });

  test("three and more presses are triple_press, aborted sequences nothing", () => {
    const t = new SwitchEventTranslator(true);
    expect(t.translate({ cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 3 }, number: 1 })?.event).toBe("triple_press");
    expect(t.translate({ cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 5 }, number: 2 })?.event).toBe("triple_press");
    expect(t.translate({ cluster: "switch", name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 0 }, number: 3 })).toBeUndefined();
  });

  test("without MultiPress InitialPress is a press; long press and release", () => {
    const t = new SwitchEventTranslator(false);
    expect(t.translate({ cluster: "switch", name: "initialPress", number: 1 })).toEqual({ event: "press", seq: 1 });
    expect(t.translate({ cluster: "switch", name: "longPress", number: 2 })).toEqual({ event: "long_press", seq: 2 });
    expect(t.translate({ cluster: "switch", name: "longRelease", number: 3 })).toEqual({ event: "long_release", seq: 3 });
  });

  test("repeated or older event numbers are dropped (resubscription)", () => {
    const t = new SwitchEventTranslator(true, 20n);
    expect(t.translate({ cluster: "switch", name: "longPress", number: 20 })).toBeUndefined();
    expect(t.translate({ cluster: "switch", name: "longPress", number: 21n })).toEqual({ event: "long_press", seq: 21 });
    expect(t.translate({ cluster: "switch", name: "longPress", number: 21n })).toBeUndefined();
    expect(t.lastNumber).toBe(21n);
  });
});

describe("buttonEvents", () => {
  test("from features", () => {
    expect(buttonEvents({ momentarySwitch: true })).toEqual(["press"]);
    expect(buttonEvents({ momentarySwitch: true, momentarySwitchMultiPress: true, momentarySwitchLongPress: true })).toEqual([
      "press",
      "double_press",
      "triple_press",
      "long_press",
      "long_release",
    ]);
  });
});

describe("LockEventTranslator", () => {
  const ev = (name: string, payload: Record<string, unknown>, number: number) => ({ cluster: "doorLock" as const, name, payload, number });

  test("operations with their source, alarms without", () => {
    const t = new LockEventTranslator();
    expect(t.translate(ev("lockOperation", { lockOperationType: 1, operationSource: 3 }, 1))).toEqual({ event: "unlocked", seq: 1, source: "keypad" });
    expect(t.translate(ev("lockOperation", { lockOperationType: 4, operationSource: 7 }, 2))).toEqual({ event: "unlatched", seq: 2, source: "remote" });
    expect(t.translate(ev("doorLockAlarm", { alarmCode: 6 }, 3))).toEqual({ event: "forced_open", seq: 3 });
    expect(t.translate(ev("lockOperationError", { lockOperationType: 0, operationSource: 1, operationError: 1 }, 4))).toEqual({ event: "operation_error", seq: 4, source: "manual" });
  });

  test("unknown kinds and repeated numbers are dropped", () => {
    const t = new LockEventTranslator(5);
    expect(t.translate(ev("lockOperation", { lockOperationType: 0 }, 5))).toBeUndefined();
    expect(t.translate(ev("doorLockAlarm", { alarmCode: 3 }, 6))).toBeUndefined();
    expect(t.translate(ev("lockOperation", { lockOperationType: 2 }, 7))).toBeUndefined();
    expect(t.translate(ev("lockUserChange", {}, 8))).toBeUndefined();
    expect(t.lastNumber).toBe(8n);
  });
});

describe("RotaryEventTranslator", () => {
  const ev = (name: string, payload: Record<string, unknown>, number: number) => ({ cluster: "switch" as const, name, payload, number });

  test("every detent at once, the completion only adds what was missed", () => {
    const t = new RotaryEventTranslator("rotate_cw");
    expect(t.translate(ev("initialPress", { newPosition: 1 }, 1))).toEqual({ event: "rotate_cw", seq: 1, steps: 1 });
    expect(t.translate(ev("shortRelease", {}, 2))).toBeUndefined();
    expect(t.translate(ev("multiPressOngoing", { currentNumberOfPressesCounted: 3 }, 3))).toEqual({ event: "rotate_cw", seq: 3, steps: 2 });
    expect(t.translate(ev("multiPressComplete", { totalNumberOfPressesCounted: 5 }, 4))).toEqual({ event: "rotate_cw", seq: 4, steps: 2 });
    // The next turn starts counting anew; a completion without new detents reports nothing.
    expect(t.translate(ev("initialPress", {}, 5))).toEqual({ event: "rotate_cw", seq: 5, steps: 1 });
    expect(t.translate(ev("multiPressComplete", { totalNumberOfPressesCounted: 1 }, 6))).toBeUndefined();
    expect(t.translate(ev("multiPressComplete", { totalNumberOfPressesCounted: 1 }, 6))).toBeUndefined();
  });
});
