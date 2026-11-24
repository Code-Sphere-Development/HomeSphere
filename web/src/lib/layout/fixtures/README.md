# Layout fixtures

Shared test data for the grid placement of layout version 3. The Go test
`TestPlaceFixtures` (`internal/dashboards`) runs `Place` over every `*.json`
here; the TypeScript engine (`place`, applied to the sections of each tab)
reads the same files, so both implementations stay identical.

Each file is one case:

```json
{
  "name": "row-major-fill",
  "description": "what the case shows",
  "cols": 4,
  "input":    { "version": 3, "fit": false, "tabs": [ { "id": "main", "subheader": [], "sections": [ ... ] } ] },
  "expected": { "version": 3, "fit": false, "tabs": [ { "id": "main", "subheader": [], "sections": [ ... ] } ] }
}
```

- `cols` is the grid width (4 phone, 8 tablet, 12 desktop).
- `input` is a layout where some widgets lack `x`/`y`; `expected` is what
  `Place(input, cols)` returns: the same layout with the missing `x`/`y` filled.
- Rules: every tab is placed on its own and its subheader stays as it is; per
  section, widgets with both `x` and `y` keep their cells; the others
  (also those with only one of the two) are placed in list order on the first
  free spot scanning rows top to bottom and columns left to right. A widget with
  `w` or `h` below 1 or `w` above `cols` stays without position.
- Compare as JSON values (key order and absent `x`/`y` vs. `null` do not matter:
  an unplaced widget has no `x`/`y` key).
