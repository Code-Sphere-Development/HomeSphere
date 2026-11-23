# Recurrence fixtures

Shared test data for the recurrence rules of tasks (spec §5). The Go test
`TestRecurFixtures` (`internal/tasks`) runs `Next` and `Occurrences` over
every `*.json` here; the TypeScript port (`$lib/recur`, used for the preview
of the rule editor) reads the same files, so both implementations stay
identical.

Each file is one rule with cases:

```json
{
  "name": "what the rule shows",
  "rule": { "freq": "weekly", "interval": 1, "weekdays": ["mo"], "mode": "fixed" },
  "next": [
    { "due": "2026-11-02", "done_on": "2026-11-18", "today": "2026-11-18",
      "next": "2026-11-23", "skipped": ["2026-11-09", "2026-11-16"] }
  ],
  "occurrences": [
    { "first": "2026-11-02", "from": "2026-11-01", "to": "2026-11-30",
      "dates": ["2026-11-02", "2026-11-09", "2026-11-16", "2026-11-23", "2026-11-30"] }
  ]
}
```

- `next`: completing the task due on `due` on the day `done_on` (with `today`)
  gives the new due date `next` and the planned dates passed over (`skipped`,
  at most the latest 50).
- `occurrences`: the planned dates in [`from`, `to`] of the series starting at
  `first` (an `after_done` rule has only `first`).
- Dates are civil dates (`YYYY-MM-DD`), without time zone.
