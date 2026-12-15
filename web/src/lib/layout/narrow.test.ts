import { expect, test } from 'vitest';
import { desktopMinCells, needsWidening } from './narrow';
import type { SectionV2, WidgetV2 } from './types';

const w = (type: string, width: number): WidgetV2 => ({ id: `${type}${width}`, type, x: 0, y: 0, w: width, h: 1 });
const section = (widgets: WidgetV2[], sw?: number): SectionV2 => ({ id: 's', title: '', area_id: '', collapsible: false, ...(sw ? { w: sw } : {}), widgets });

// 12 columns, gap 8: a 2-cell tile is 2 * cell + 8 wide; the minimum is 9.5 rem = 152 px.
test('a content area too narrow for 2-cell tiles needs more cells, a wide one needs none', () => {
  expect(desktopMinCells(735, 8, 16)).toBe(3); // 1024 px wide with the sidebar open
  expect(desktopMinCells(1152, 8, 16)).toBe(0); // 1440 px
  expect(desktopMinCells(1631, 8, 16)).toBe(0); // 1920 px
  expect(desktopMinCells(0, 8, 16)).toBe(0); // not measured yet
});

test('the threshold is where a 2-cell tile reaches 9.5 rem', () => {
  expect(desktopMinCells(72 * 12 + 88, 8, 16)).toBe(0); // cell 72: 152 px
  expect(desktopMinCells(71 * 12 + 88, 8, 16)).toBe(3); // cell 71: 150 px
  expect(desktopMinCells(991, 8, 16)).toBe(0); // 1280 px wide with the sidebar open: the desktop layout stays
});

test('only layouts with narrow tiles of the tile family need the rebuild', () => {
  expect(needsWidening([section([w('tile', 2)])], 12, 3)).toBe(true);
  expect(needsWidening([section([w('tile', 3)])], 12, 3)).toBe(false);
  expect(needsWidening([section([w('tile', 2)])], 12, 0)).toBe(false);
  // charts and lists are not part of the tile family
  expect(needsWidening([section([w('energy_chart', 2), w('list', 1)])], 12, 3)).toBe(false);
  // a section narrower than the minimum can't be widened beyond itself
  expect(needsWidening([section([w('tile', 2)], 2)], 12, 3)).toBe(false);
});
