import { describe, expect, it } from 'vitest';
import {
  addWidget,
  breakpointFor,
  gridWidthFor,
  normalizeLayout,
  placedLayouts,
  removeWidget,
  removeWidgetTypes,
  setCollapsed,
  setGrid,
} from './layout.ts';
import type { DashboardLayout, WidgetInstance } from './model.ts';

const sizeOf = () => ({ w: 4, h: 2 });
const widget = (id: string): WidgetInstance => ({ id, type: 'x', config: {} });

describe('breakpointFor', () => {
  it('picks the widest range the width reaches', () => {
    expect(breakpointFor(1000)).toBe('lg');
    expect(breakpointFor(999)).toBe('md');
    expect(breakpointFor(640)).toBe('md');
    expect(breakpointFor(639)).toBe('sm');
    expect(breakpointFor(1779)).toBe('lg');
    expect(breakpointFor(1780)).toBe('xl');
    expect(breakpointFor(2228)).toBe('xxl');
  });
});

describe('gridWidthFor', () => {
  it('caps columns at 120px and lets the next range take over at 100px columns', () => {
    expect(gridWidthFor(1298)).toBe(1298);
    // 12 columns of 120px and 11 gaps.
    expect(gridWidthFor(1700)).toBe(1572);
    expect(gridWidthFor(1824)).toBe(1824);
    expect(gridWidthFor(2200)).toBe(2100);
    expect(gridWidthFor(2464)).toBe(2464);
  });
});

describe('placedLayouts', () => {
  it('keeps the wide grid as placed and stacks narrower ones by order, not position', () => {
    // A tall center column beside two stacked side columns, like the default dashboard.
    const layouts = placedLayouts([
      { i: 'left', x: 0, y: 0, w: 4, h: 6, order: 2 },
      { i: 'center', x: 4, y: 0, w: 4, h: 12, order: 1 },
      { i: 'right', x: 8, y: 0, w: 4, h: 6, order: 3 },
    ]);
    expect(layouts.lg).toEqual([
      { i: 'left', x: 0, y: 0, w: 4, h: 6 },
      { i: 'center', x: 4, y: 0, w: 4, h: 12 },
      { i: 'right', x: 8, y: 0, w: 4, h: 6 },
    ]);
    expect(layouts.sm?.map((item) => [item.i, item.y])).toEqual([['center', 0], ['left', 12], ['right', 18]]);
    expect(layouts.md?.map((item) => [item.i, item.x, item.y])).toEqual([['center', 0, 0], ['left', 4, 0], ['right', 0, 12]]);
  });
});

describe('normalizeLayout', () => {
  it('derives every breakpoint in widget order when nothing was saved', () => {
    const layout: DashboardLayout = { version: 1, widgets: [widget('a'), widget('b'), widget('c')], layouts: {} };

    const result = normalizeLayout(layout, sizeOf);

    expect(result.layouts.lg).toEqual([
      { i: 'a', x: 0, y: 0, w: 4, h: 2 },
      { i: 'b', x: 4, y: 0, w: 4, h: 2 },
      { i: 'c', x: 8, y: 0, w: 4, h: 2 },
    ]);
    expect(result.layouts.md).toEqual([
      { i: 'a', x: 0, y: 0, w: 4, h: 2 },
      { i: 'b', x: 4, y: 0, w: 4, h: 2 },
      { i: 'c', x: 0, y: 2, w: 4, h: 2 },
    ]);
    expect(result.layouts.sm).toEqual([
      { i: 'a', x: 0, y: 0, w: 4, h: 2 },
      { i: 'b', x: 0, y: 2, w: 4, h: 2 },
      { i: 'c', x: 0, y: 4, w: 4, h: 2 },
    ]);
  });

  it('keeps saved positions, clamps them to the columns and appends unplaced widgets below', () => {
    const layout: DashboardLayout = {
      version: 1,
      widgets: [widget('a'), widget('b')],
      layouts: {
        lg: [
          { i: 'a', x: 8, y: 0, w: 4, h: 3 },
          { i: 'ghost', x: 0, y: 0, w: 4, h: 3 },
        ],
        md: [{ i: 'a', x: 6, y: 0, w: 4, h: 3 }],
      },
    };

    const result = normalizeLayout(layout, sizeOf);

    expect(result.layouts.lg).toEqual([
      { i: 'a', x: 8, y: 0, w: 4, h: 3 },
      { i: 'b', x: 0, y: 3, w: 4, h: 2 },
    ]);
    expect(result.layouts.md).toEqual([
      { i: 'a', x: 4, y: 0, w: 4, h: 3 },
      { i: 'b', x: 0, y: 3, w: 4, h: 2 },
    ]);
    expect(result.layouts.sm).toEqual([
      { i: 'a', x: 0, y: 0, w: 4, h: 3 },
      { i: 'b', x: 0, y: 3, w: 4, h: 2 },
    ]);
  });

  it('keeps layouts of breakpoints it does not know', () => {
    const tv = [{ i: 'a', x: 0, y: 0, w: 2, h: 2 }];
    const layout: DashboardLayout = { version: 1, widgets: [widget('a')], layouts: { tv } };

    expect(normalizeLayout(layout, sizeOf).layouts.tv).toEqual(tv);
  });

  it('spreads a saved 12-column layout over wider grids at the same sizes, packed without overlaps', () => {
    // A tall left column beside two short stacks, saved before the wider grids existed.
    const lg = [
      { i: 'tall', x: 0, y: 0, w: 4, h: 10 },
      { i: 'b', x: 4, y: 0, w: 4, h: 3 },
      { i: 'c', x: 8, y: 0, w: 4, h: 4 },
      { i: 'd', x: 4, y: 3, w: 4, h: 3 },
      { i: 'e', x: 8, y: 4, w: 4, h: 2 },
    ];
    const layout: DashboardLayout = {
      version: 1,
      widgets: ['tall', 'b', 'c', 'd', 'e'].map(widget),
      layouts: { lg },
    };

    const result = normalizeLayout(layout, sizeOf);

    expect(result.layouts.lg).toEqual(lg);
    // 16 columns: d takes the empty fourth stack, then e goes under b, the lowest one.
    expect(result.layouts.xl).toEqual([
      { i: 'tall', x: 0, y: 0, w: 4, h: 10 },
      { i: 'b', x: 4, y: 0, w: 4, h: 3 },
      { i: 'c', x: 8, y: 0, w: 4, h: 4 },
      { i: 'd', x: 12, y: 0, w: 4, h: 3 },
      { i: 'e', x: 4, y: 3, w: 4, h: 2 },
    ]);
    expect(result.layouts.xxl?.map((item) => [item.i, item.x, item.y])).toEqual([
      ['tall', 0, 0], ['b', 4, 0], ['c', 8, 0], ['d', 12, 0], ['e', 16, 0],
    ]);
  });
});

describe('layout edits', () => {
  it('adds a widget below the existing ones in every breakpoint', () => {
    const base = normalizeLayout({ version: 1, widgets: [widget('a')], layouts: {} }, sizeOf);

    const result = addWidget(base, widget('b'), sizeOf);

    expect(result.widgets.map((w) => w.id)).toEqual(['a', 'b']);
    expect(result.layouts.sm?.map((item) => item.i)).toEqual(['a', 'b']);
    expect(result.layouts.lg?.find((item) => item.i === 'b')).toEqual({ i: 'b', x: 0, y: 2, w: 4, h: 2 });
  });

  it('removes a widget and its positions everywhere', () => {
    const base = normalizeLayout({ version: 1, widgets: [widget('a'), widget('b')], layouts: {} }, sizeOf);

    const result = removeWidget(base, 'a');

    expect(result.widgets.map((w) => w.id)).toEqual(['b']);
    for (const items of Object.values(result.layouts)) expect(items.map((item) => item.i)).toEqual(['b']);
  });

  it('drops every widget of the retired types with its positions and keeps the rest untouched', () => {
    const typed = (id: string, type: string): WidgetInstance => ({ id, type, config: { keep: id } });
    const base = normalizeLayout(
      { version: 1, widgets: [typed('a', 'school'), typed('b', 'memo'), typed('c', 'school'), typed('d', 'future')], layouts: {} },
      sizeOf,
    );

    const result = removeWidgetTypes(base, { school: true });

    expect(result.widgets).toEqual([typed('b', 'memo'), typed('d', 'future')]);
    for (const items of Object.values(result.layouts)) expect(items.map((item) => item.i)).toEqual(['b', 'd']);
    expect(removeWidgetTypes(base, { absent: true })).toBe(base);
  });

  it('stores grid positions for one breakpoint only and drops unknown widgets', () => {
    const base = normalizeLayout({ version: 1, widgets: [widget('a')], layouts: {} }, sizeOf);

    const result = setGrid(base, 'md', [
      { i: 'a', x: 1, y: 2, w: 3, h: 4 },
      { i: 'ghost', x: 0, y: 0, w: 1, h: 1 },
    ]);

    expect(result.layouts.md).toEqual([{ i: 'a', x: 1, y: 2, w: 3, h: 4 }]);
    expect(result.layouts.lg).toEqual(base.layouts.lg);
  });

  it('keeps the stored height of a collapsed widget when the grid reports its one-row size', () => {
    const folded: WidgetInstance = { id: 'a', type: 'x', config: setCollapsed({ keep: 1 }, true) };
    const base = normalizeLayout({ version: 1, widgets: [folded, widget('b')], layouts: {} }, sizeOf);

    const result = setGrid(base, 'lg', [
      { i: 'a', x: 4, y: 0, w: 4, h: 1 },
      { i: 'b', x: 0, y: 1, w: 4, h: 3 },
    ]);

    expect(result.layouts.lg).toEqual([
      { i: 'a', x: 4, y: 0, w: 4, h: 2 },
      { i: 'b', x: 0, y: 1, w: 4, h: 3 },
    ]);
    expect(setCollapsed(folded.config, false)).toEqual({ keep: 1 });
  });
});
