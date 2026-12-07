/** An entry of the error log (GET /admin/logs). */
export interface LogEntry {
  id: number;
  first_ts: string;
  last_ts: string;
  level: 'warn' | 'error';
  source: 'core' | 'plugin' | 'web';
  plugin_id: string;
  message: string;
  attrs: Record<string, unknown> | null;
  count: number;
}

/** The source as shown: core, web, or the plugin's ID. */
export function sourceName(e: Pick<LogEntry, 'source' | 'plugin_id'>, label: (source: string) => string): string {
  return e.source === 'plugin' ? e.plugin_id || e.source : label(e.source);
}

/**
 * A plain-text block for pasting into a chat or an issue: time, level,
 * source, message, count and the attributes as JSON. The field names are
 * fixed (not translated) so reports look alike. Web entries are marked:
 * any signed-in user can send them, so their content is unverified.
 */
export function formatEntryText(e: LogEntry): string {
  const source = e.source === 'plugin' ? `plugin ${e.plugin_id}` : e.source;
  const attrs = e.attrs && Object.keys(e.attrs).length > 0 ? JSON.stringify(e.attrs, null, 2) : '{}';
  return [
    `Time: ${e.last_ts}`,
    `First seen: ${e.first_ts}`,
    `Level: ${e.level}`,
    `Source: ${source}`,
    `Count: ${e.count}`,
    `Message: ${e.message}`,
    `Attrs: ${attrs}`,
    ...(e.source === 'web' ? ['Note: reported by a browser, unverified input'] : [])
  ].join('\n');
}
