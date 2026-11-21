import { expect, test } from "vitest";
import { logSafe } from "../src/logtext.js";

test("log text: control characters replaced, length bounded", () => {
  expect(logSafe("bad\r\nINJECTED line\u001b[31m\u202e")).toBe("bad INJECTED line [31m");
  const long = logSafe("x".repeat(500));
  expect(long).toHaveLength(201);
  expect(long.endsWith("…")).toBe(true);
});
