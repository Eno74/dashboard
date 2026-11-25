// Pure operations on the dashboard layout document (docs/data-model.md).
// Widget kinds are unknown here: callers pass sizes in, and widgets of an
// unknown type stay in the document untouched.
import { isRecord } from './guards.ts';
import type { DashboardLayout, GridItem, WidgetInstance } from './model.ts';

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

function isWidgetInstance(value: unknown): value is WidgetInstance {
  if (!isRecord(value)) return false;
  return typeof value.id === 'string' && typeof value.type === 'string' && isRecord(value.config);
}

/** Shape check for a stored layout document; anything else is ignored and the default layout is used. */
export function isDashboardLayout(value: unknown): value is DashboardLayout {
  if (!isRecord(value) || value.version !== 1) return false;
  const { widgets, layouts } = value;
  if (!Array.isArray(widgets) || !widgets.every(isWidgetInstance)) return false;
  if (!isRecord(layouts)) return false;
  return Object.values(layouts).every((items) => Array.isArray(items) && items.every(isGridItem));
}

// Grid numbers shared by the dashboard grid and the page grid; styles/layout.css
// repeats GRID_GAP (--grid-gap) and the lg/md widths in its media and container queries.

/** Grid columns per screen-width range. Keys are the breakpoint names used in DashboardLayout.layouts. */
export const COLS = { lg: 12, md: 8, sm: 4 } as const;

/** Minimum container width in pixels of each range. */
export const BREAKPOINTS = { lg: 1000, md: 640, sm: 0 } as const;

/** Height in pixels of one dashboard grid row; widget heights count these rows. */
export const GRID_ROW_HEIGHT = 48;

/** Pixels between grid cells, horizontally and vertically. */
export const GRID_GAP = 12;

export interface Size {
  w: number;
  h: number;
}

type SizeOf = (widget: WidgetInstance) => Size;

const BREAKPOINT_NAMES = Object.keys(COLS) as (keyof typeof COLS)[];

/** The breakpoint a container of this pixel width falls in. */
export function breakpointFor(width: number): keyof typeof COLS {
  if (width >= BREAKPOINTS.lg) return 'lg';
  return width >= BREAKPOINTS.md ? 'md' : 'sm';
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

/** A fixed grid position on the widest grid plus the stacking position on narrower ones. */
export interface Placement extends GridItem {
  order: number;
}

/**
 * Layouts for fixed placements: the widest breakpoint as given, every narrower one stacked in
 * `order` (smallest first) and wrapped into rows like text.
 */
export function placedLayouts(items: readonly Placement[]): Record<string, GridItem[]> {
  const stacked = [...items].sort((a, b) => a.order - b.order);
  const layouts: Record<string, GridItem[]> = {};
  BREAKPOINT_NAMES.forEach((name, index) => {
    layouts[name] =
      index === 0 ? items.map((item) => clamp(item, COLS[name])) : flow(stacked, COLS[name], 0);
  });
  return layouts;
}

/**
 * Returns a layout with a grid position in every known breakpoint for every
 * widget. A missing breakpoint is derived from the widest saved one in reading
 * order; widgets without a position are appended below the others. Positions
 * of widgets that are not in the document are dropped. Other breakpoint keys
 * are kept as they are.
 */
export function normalizeLayout(layout: DashboardLayout, sizeOf: SizeOf): DashboardLayout {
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
  const reference = BREAKPOINT_NAMES.map((name) => saved.get(name)).find((items) => items !== undefined);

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
      layouts[name] = flow([...base, ...missing], cols, 0);
    } else {
      const kept = own.map((item) => clamp(item, cols));
      const belowKept = kept.reduce((max, item) => Math.max(max, item.y + item.h), 0);
      layouts[name] = [...kept, ...flow(missing, cols, belowKept)];
    }
  }
  return { version: 1, widgets: layout.widgets, layouts };
}

/** Appends a widget; it is placed below the existing ones in every breakpoint. */
export function addWidget(layout: DashboardLayout, instance: WidgetInstance, sizeOf: SizeOf): DashboardLayout {
  return normalizeLayout({ ...layout, widgets: [...layout.widgets, instance] }, sizeOf);
}

/** Removes a widget and its positions in every breakpoint. */
export function removeWidget(layout: DashboardLayout, id: string): DashboardLayout {
  const layouts: Record<string, GridItem[]> = {};
  for (const [name, items] of Object.entries(layout.layouts)) {
    layouts[name] = items.filter((item) => item.i !== id);
  }
  return { version: 1, widgets: layout.widgets.filter((widget) => widget.id !== id), layouts };
}

/** Removes every widget whose type is a key of `types` with its positions; returns the same layout when none match. */
export function removeWidgetTypes(layout: DashboardLayout, types: Readonly<Record<string, true>>): DashboardLayout {
  const removed = new Set(layout.widgets.filter((widget) => Object.hasOwn(types, widget.type)).map((widget) => widget.id));
  if (removed.size === 0) return layout;
  const layouts: Record<string, GridItem[]> = {};
  for (const [name, items] of Object.entries(layout.layouts)) {
    layouts[name] = items.filter((item) => !removed.has(item.i));
  }
  return { version: 1, widgets: layout.widgets.filter((widget) => !removed.has(widget.id)), layouts };
}

/** Replaces one widget's config. */
export function setWidgetConfig(layout: DashboardLayout, id: string, config: Record<string, unknown>): DashboardLayout {
  return {
    ...layout,
    widgets: layout.widgets.map((widget) => (widget.id === id ? { ...widget, config } : widget)),
  };
}

/** Stores the positions the grid reports after a drag or resize for one breakpoint. */
export function setGrid(layout: DashboardLayout, breakpoint: string, items: readonly GridItem[]): DashboardLayout {
  const known = new Set(layout.widgets.map((widget) => widget.id));
  const positions = items.filter((item) => known.has(item.i)).map(({ i, x, y, w, h }) => ({ i, x, y, w, h }));
  return { ...layout, layouts: { ...layout.layouts, [breakpoint]: positions } };
}
