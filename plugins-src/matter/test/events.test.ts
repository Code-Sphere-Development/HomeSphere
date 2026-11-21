import { describe, expect, test } from "vitest";
import { buttonEvents, SwitchEventTranslator } from "../src/events.js";

describe("SwitchEventTranslator", () => {
  test("MultiPressComplete(2) is double_press", () => {
    const t = new SwitchEventTranslator(true);
    expect(t.translate({ name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 2 }, number: 9 })).toEqual({ event: "double_press", seq: 9 });
  });

  test("InitialPress followed by MultiPressComplete(1) is exactly one press", () => {
    const t = new SwitchEventTranslator(true);
    const out = [
      t.translate({ name: "initialPress", payload: { newPosition: 1 }, number: 10 }),
      t.translate({ name: "shortRelease", payload: { previousPosition: 1 }, number: 11 }),
      t.translate({ name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 1 }, number: 12 }),
    ].filter((e) => e !== undefined);
    expect(out).toEqual([{ event: "press", seq: 12 }]);
  });

  test("MultiPress twice: two events with increasing seq", () => {
    const t = new SwitchEventTranslator(true);
    const seq = [4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15];
    const names = ["initialPress", "shortRelease", "initialPress", "multiPressOngoing", "shortRelease", "multiPressComplete"];
    const out = seq
      .map((n, i) =>
        t.translate({ name: names[i % 6]!, payload: names[i % 6] === "multiPressComplete" ? { totalNumberOfPressesCounted: 2 } : {}, number: n }),
      )
      .filter((e) => e !== undefined);
    expect(out).toEqual([
      { event: "double_press", seq: 9 },
      { event: "double_press", seq: 15 },
    ]);
  });

  test("three and more presses are triple_press, aborted sequences nothing", () => {
    const t = new SwitchEventTranslator(true);
    expect(t.translate({ name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 3 }, number: 1 })?.event).toBe("triple_press");
    expect(t.translate({ name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 5 }, number: 2 })?.event).toBe("triple_press");
    expect(t.translate({ name: "multiPressComplete", payload: { totalNumberOfPressesCounted: 0 }, number: 3 })).toBeUndefined();
  });

  test("without MultiPress InitialPress is a press; long press and release", () => {
    const t = new SwitchEventTranslator(false);
    expect(t.translate({ name: "initialPress", number: 1 })).toEqual({ event: "press", seq: 1 });
    expect(t.translate({ name: "longPress", number: 2 })).toEqual({ event: "long_press", seq: 2 });
    expect(t.translate({ name: "longRelease", number: 3 })).toEqual({ event: "long_release", seq: 3 });
  });

  test("repeated or older event numbers are dropped (resubscription)", () => {
    const t = new SwitchEventTranslator(true, 20n);
    expect(t.translate({ name: "longPress", number: 20 })).toBeUndefined();
    expect(t.translate({ name: "longPress", number: 21n })).toEqual({ event: "long_press", seq: 21 });
    expect(t.translate({ name: "longPress", number: 21n })).toBeUndefined();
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
