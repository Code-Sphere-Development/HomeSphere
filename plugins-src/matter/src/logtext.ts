// Text from outside (errors of matter.js, devices) made fit for the log.

/** One log line: control and format characters (CR/LF included) replaced, at most max characters. */
export function logSafe(text: string, max = 200): string {
  const clean = text.replace(/[\p{Cc}\p{Cf}]+/gu, " ").trim();
  return clean.length > max ? `${clean.slice(0, max)}…` : clean;
}
