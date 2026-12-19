// Pure operations on the dashboard layout document (docs/data-model.md).
// Widget kinds are unknown here: callers pass sizes in, and widgets of an
// unknown type stay in the document untouched.
import { isRecord } from './guards.ts';
import type { DashboardLayout, GridItem, PageGrid, WidgetInstance } from './model.ts';

function isNonNegativeInt(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

function isGridItem(value: unknown): value is GridItem {
  if (!isRecord(value)) return false;
  return (
    typeof value.i === 'string' &&
    isNonNegativeInt(value.x) &&
    isNonNegativeInt(value.y) &&
    isNonNegativeInt(value.w) &&
    value.w > 0 &&
    isNonNegativeInt(value.h) &&
    value.h > 0
  );
}

export function isWidgetInstance(value: unknown): value is WidgetInstance {
  if (!isRecord(value)) return false;
  return typeof value.id === 'string' && typeof value.type === 'string' && isRecord(value.config);
}

/** Shape check for the widgets and positions of one grid. */
export function isPageGrid(value: unknown): value is PageGrid {
  if (!isRecord(value)) return false;
  const { widgets, layouts } = value;
  if (!Array.isArray(widgets) || !widgets.every(isWidgetInstance)) return false;
  if (!isRecord(layouts)) return false;
  return Object.values(layouts).every((items) => Array.isArray(items) && items.every(isGridItem));
}

/** Shape check for a stored version 1 layout document; anything else is ignored and the default layout is used. */
export function isDashboardLayout(value: unknown): value is DashboardLayout {
  return isRecord(value) && value.version === 1 && isPageGrid(value);
}

// Grid numbers shared by the dashboard grid and the page grid; styles/layout.css
// repeats GRID_GAP (--grid-gap) and the lg/md widths in its media and container queries.

/**
 * Dashboard grid columns per screen-width range, widest first. Keys are the breakpoint names used in
 * DashboardLayout.layouts. Wide screens get more columns instead of wider ones, so a widget keeps
 * its size and the extra width holds more widgets.
 */
export const COLS = { xxl: 20, xl: 16, lg: 12, md: 8, sm: 4 } as const;

/** Pixels between grid cells, horizontally and vertically. */
export const GRID_GAP = 12;

/** Widest a dashboard column grows; a wider container centres the grid until the next range starts. */
export const MAX_COL_WIDTH = 120;

/**
 * Minimum container width in pixels of each range. xl and xxl start where their columns are 100px
 * wide (cols * 100 + gaps), so columns stay between 100px and MAX_COL_WIDTH on wide screens.
 */
export const BREAKPOINTS = { xxl: 20 * 100 + 19 * GRID_GAP, xl: 16 * 100 + 15 * GRID_GAP, lg: 1000, md: 640, sm: 0 } as const;

/** Height in pixels of one dashboard grid row; widget heights count these rows. */
export const GRID_ROW_HEIGHT = 48;

export interface Size {
  w: number;
  h: number;
}

export type SizeOf = (widget: WidgetInstance) => Size;

const BREAKPOINT_NAMES = Object.keys(COLS) as (keyof typeof COLS)[];

/** The breakpoint a container of this pixel width falls in. */
export function breakpointFor(width: number): keyof typeof COLS {
  return BREAKPOINT_NAMES.find((name) => width >= BREAKPOINTS[name]) ?? 'sm';
}

/** Width of the dashboard grid in a container this wide: the container, capped so no column exceeds MAX_COL_WIDTH. */
export function gridWidthFor(width: number): number {
  const cols = COLS[breakpointFor(width)];
  return Math.min(width, cols * MAX_COL_WIDTH + (cols - 1) * GRID_GAP);
}

function clamp(item: GridItem, cols: number): GridItem {
  const w = Math.max(1, Math.min(item.w, cols));
  const x = Math.max(0, Math.min(item.x, cols - w));
  return { i: item.i, x, y: Math.max(0, item.y), w, h: Math.max(1, item.h) };
}

/** Places items left to right in rows, starting at startY. */
function flow(items: readonly { i: string; w: number; h: number }[], cols: number, startY: number): GridItem[] {
  const placed: GridItem[] = [];
  let x = 0;
  let y = startY;
  let rowHeight = 0;
  for (const item of items) {
    const w = Math.max(1, Math.min(item.w, cols));
    const h = Math.max(1, item.h);
    if (x + w > cols) {
      x = 0;
      y += rowHeight;
      rowHeight = 0;
    }
    placed.push({ i: item.i, x, y, w, h });
    x += w;
    rowHeight = Math.max(rowHeight, h);
  }
  return placed;
}

/**
 * Places items in order, each in the columns where it can sit highest (leftmost on a tie), so
 * stacks of different heights fill a wider grid without gaps or overlaps.
 */
function pack(items: readonly { i: string; w: number; h: number }[], cols: number): GridItem[] {
  const tops = new Array<number>(cols).fill(0);
  return items.map((item) => {
    const w = Math.max(1, Math.min(item.w, cols));
    const h = Math.max(1, item.h);
    let x = 0;
    let y = Number.POSITIVE_INFINITY;
    for (let left = 0; left + w <= cols; left++) {
      const top = Math.max(...tops.slice(left, left + w));
      if (top < y) {
        x = left;
        y = top;
      }
    }
    tops.fill(y + h, x, x + w);
    return { i: item.i, x, y, w, h };
  });
}

/** A fixed position on the 12-column grid plus the stacking position on narrower ones. */
export interface Placement extends GridItem {
  order: number;
}

/**
 * Layouts for fixed placements: the 12-column grid (lg) as given, every narrower one stacked in
 * `order` (smallest first) and wrapped into rows like text. Wider grids are left to normalizeLayout,
 * which packs them from lg.
 */
export function placedLayouts(items: readonly Placement[]): Record<string, GridItem[]> {
  const stacked = [...items].sort((a, b) => a.order - b.order);
  const layouts: Record<string, GridItem[]> = {};
  for (const name of BREAKPOINT_NAMES) {
    if (COLS[name] === COLS.lg) layouts[name] = items.map((item) => clamp(item, COLS[name]));
    else if (COLS[name] < COLS.lg) layouts[name] = flow(stacked, COLS[name], 0);
  }
  return layouts;
}

/**
 * Returns a layout with a grid position in every known breakpoint for every
 * widget. A missing breakpoint is derived from the widest saved one in reading
 * order: a wider grid packs each widget into the columns where it sits highest
 * (a saved 12-column dashboard spreads over 16 or 20 columns at its own sizes),
 * a narrower one wraps them into rows. Widgets without a position are appended
 * below the others. Positions of widgets that are not in the document are
 * dropped. Other breakpoint keys are kept as they are.
 */
export function normalizeLayout<T extends object>(layout: T & PageGrid, sizeOf: SizeOf): T & PageGrid {
  const known = new Set(layout.widgets.map((widget) => widget.id));
  const saved = new Map<string, GridItem[]>();
  for (const [name, items] of Object.entries(layout.layouts)) {
    const seen = new Set<string>();
    saved.set(
      name,
      items.filter((item) => {
        if (!known.has(item.i) || seen.has(item.i)) return false;
        seen.add(item.i);
        return true;
      }),
    );
  }
  const referenceName = BREAKPOINT_NAMES.find((name) => saved.has(name));
  const reference = referenceName === undefined ? undefined : saved.get(referenceName);

  const layouts: Record<string, GridItem[]> = { ...layout.layouts };
  for (const name of BREAKPOINT_NAMES) {
    const cols = COLS[name];
    const own = saved.get(name);
    // A derived breakpoint keeps the reference's reading order; only the width fits the new column count.
    const base = own ?? [...(reference ?? [])].sort((a, b) => a.y - b.y || a.x - b.x);
    const placed = new Set(base.map((item) => item.i));
    const missing = layout.widgets
      .filter((widget) => !placed.has(widget.id))
      .map((widget) => ({ i: widget.id, ...sizeOf(widget) }));
    if (own === undefined) {
      const wider = referenceName !== undefined && cols > COLS[referenceName];
      layouts[name] = wider ? pack([...base, ...missing], cols) : flow([...base, ...missing], cols, 0);
    } else {
      const kept = own.map((item) => clamp(item, cols));
      const belowKept = kept.reduce((max, item) => Math.max(max, item.y + item.h), 0);
      layouts[name] = [...kept, ...flow(missing, cols, belowKept)];
    }
  }
  return { ...layout, layouts };
}

/** Appends a widget; it is placed below the existing ones in every breakpoint. */
export function addWidget<T extends object>(layout: T & PageGrid, instance: WidgetInstance, sizeOf: SizeOf): T & PageGrid {
  return normalizeLayout({ ...layout, widgets: [...layout.widgets, instance] }, sizeOf);
}

/** Removes a widget and its positions in every breakpoint. */
export function removeWidget<T extends object>(layout: T & PageGrid, id: string): T & PageGrid {
  return removeWidgetIds(layout, new Set([id]));
}

/** Removes the widgets with these ids and their positions; returns the same layout when none match. */
export function removeWidgetIds<T extends object>(layout: T & PageGrid, ids: ReadonlySet<string>): T & PageGrid {
  if (!layout.widgets.some((widget) => ids.has(widget.id))) return layout;
  const layouts: Record<string, GridItem[]> = {};
  for (const [name, items] of Object.entries(layout.layouts)) {
    layouts[name] = items.filter((item) => !ids.has(item.i));
  }
  return { ...layout, widgets: layout.widgets.filter((widget) => !ids.has(widget.id)), layouts };
}

/** Removes every widget whose type is a key of `types` with its positions; returns the same layout when none match. */
export function removeWidgetTypes<T extends object>(layout: T & PageGrid, types: Readonly<Record<string, true>>): T & PageGrid {
  return removeWidgetIds(layout, new Set(layout.widgets.filter((widget) => Object.hasOwn(types, widget.type)).map((widget) => widget.id)));
}

/** Replaces one widget's config. */
export function setWidgetConfig<T extends object>(layout: T & PageGrid, id: string, config: Record<string, unknown>): T & PageGrid {
  return { ...layout, widgets: layout.widgets.map((widget) => (widget.id === id ? { ...widget, config } : widget)) };
}

/**
 * Stores the positions the grid reports after a drag or resize for one breakpoint. A collapsed
 * widget is drawn one row tall; it keeps its stored height so it opens at its old size.
 */
export function setGrid<T extends object>(layout: T & PageGrid, breakpoint: string, items: readonly GridItem[]): T & PageGrid {
  const known = new Set(layout.widgets.map((widget) => widget.id));
  const collapsed = new Set(layout.widgets.filter(isCollapsed).map((widget) => widget.id));
  const before = new Map((layout.layouts[breakpoint] ?? []).map((item) => [item.i, item.h] as const));
  const positions = items
    .filter((item) => known.has(item.i))
    .map(({ i, x, y, w, h }) => ({ i, x, y, w, h: collapsed.has(i) ? (before.get(i) ?? h) : h }));
  return { ...layout, layouts: { ...layout.layouts, [breakpoint]: positions } };
}

/** Grid rows a collapsed widget takes: its head only. */
export const COLLAPSED_ROWS = 1;

/** Whether a widget is folded to its head (`config.collapsed`, kept per widget on this device). */
export function isCollapsed(widget: WidgetInstance): boolean {
  return widget.config.collapsed === true;
}

/** The config with the widget folded or opened; an open widget drops the key. */
export function setCollapsed(config: Record<string, unknown>, collapsed: boolean): Record<string, unknown> {
  const { collapsed: _old, ...rest } = config;
  return collapsed ? { ...rest, collapsed: true } : rest;
}
