# Layout fixtures

Shared test data for the grid placement of layout version 2. The Go test
`TestPlaceFixtures` (`internal/dashboards`) runs `Place` over every `*.json`
here; the TypeScript engine (`placement`) reads the same files, so both
implementations stay identical.

Each file is one case:

```json
{
  "name": "row-major-fill",
  "description": "what the case shows",
  "cols": 4,
  "input":    { "version": 2, "fit": false, "sections": [ ... ] },
  "expected": { "version": 2, "fit": false, "sections": [ ... ] }
}
```

- `cols` is the grid width (4 phone, 8 tablet, 12 desktop).
- `input` is a layout where some widgets lack `x`/`y`; `expected` is what
  `Place(input, cols)` returns: the same layout with the missing `x`/`y` filled.
- Rules: per section, widgets with both `x` and `y` keep their cells; the others
  (also those with only one of the two) are placed in list order on the first
  free spot scanning rows top to bottom and columns left to right. A widget with
  `w` or `h` below 1 or `w` above `cols` stays without position.
- Compare as JSON values (key order and absent `x`/`y` vs. `null` do not matter:
  an unplaced widget has no `x`/`y` key).
