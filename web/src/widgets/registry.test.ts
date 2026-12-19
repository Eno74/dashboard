import { describe, expect, it } from 'vitest';
import { normalizeLayout } from '../lib/layout.ts';
import type { DashboardLayout, GridItem } from '../lib/model.ts';
import { defaultLayout, sizeOf } from './registry.ts';

const MORNING = ['hackathons', 'calendar-month', 'todos', 'mail', 'meals', 'timetable'];
const MARKETS = ['stocks', 'crypto', 'economy'];

/** Widget types of a breakpoint's items in reading order (top to bottom, then left to right). */
function readingOrder(layout: DashboardLayout, breakpoint: string): string[] {
  const types = new Map(layout.widgets.map((widget) => [widget.id, widget.type]));
  return [...(layout.layouts[breakpoint] ?? [])]
    .sort((a, b) => a.y - b.y || a.x - b.x)
    .map((item) => types.get(item.i) ?? '');
}

function itemsByType(layout: DashboardLayout, breakpoint: string): Map<string, GridItem> {
  const types = new Map(layout.widgets.map((widget) => [widget.id, widget.type]));
  return new Map((layout.layouts[breakpoint] ?? []).map((item) => [types.get(item.i) ?? '', item]));
}

describe('defaultLayout', () => {
  it('stacks the morning check first on a phone, contests leading', () => {
    const order = readingOrder(defaultLayout(), 'sm');
    expect(order.slice(0, MORNING.length)).toEqual(MORNING);
    expect(order.slice(MORNING.length, MORNING.length + MARKETS.length)).toEqual(MARKETS);
  });

  it('puts every morning widget above the markets on the wide grid without overlaps', () => {
    const layout = defaultLayout();
    const items = itemsByType(layout, 'lg');
    const morningBottom = Math.max(...MORNING.map((type) => (items.get(type)?.y ?? 0) + (items.get(type)?.h ?? 0)));
    const marketsTop = Math.min(...MARKETS.map((type) => items.get(type)?.y ?? -1));
    expect(MORNING.every((type) => items.get(type)?.y !== undefined)).toBe(true);
    expect(morningBottom).toBeLessThanOrEqual(marketsTop);
    expect(items.get('calendar-month')).toMatchObject({ x: 0, y: 0 });

    const lgById = new Map((layout.layouts.lg ?? []).map((item) => [item.i, item]));
    for (const breakpoint of ['xxl', 'xl', 'lg']) {
      const placed = layout.layouts[breakpoint] ?? [];
      expect(placed).toHaveLength(lgById.size);
      for (const a of placed) {
        expect([a.w, a.h], `${a.i} keeps its size on ${breakpoint}`).toEqual([lgById.get(a.i)?.w, lgById.get(a.i)?.h]);
        for (const b of placed) {
          if (a === b) continue;
          const overlap = a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h;
          expect(overlap, `${a.i} overlaps ${b.i} on ${breakpoint}`).toBe(false);
        }
      }
    }
  });

  it('keeps a saved arrangement where it was', () => {
    // The previous default as a device saved it: links over todos, calendar beside, mail over stocks.
    const saved: DashboardLayout = {
      version: 1,
      widgets: [
        { id: 'l', type: 'links', config: {} },
        { id: 't', type: 'todos', config: {} },
        { id: 'c', type: 'calendar-month', config: {} },
        { id: 'm', type: 'mail', config: {} },
        { id: 's', type: 'stocks', config: {} },
      ],
      layouts: {
        lg: [
          { i: 'l', x: 0, y: 0, w: 4, h: 6 },
          { i: 't', x: 0, y: 6, w: 4, h: 7 },
          { i: 'c', x: 4, y: 0, w: 4, h: 13 },
          { i: 'm', x: 8, y: 0, w: 4, h: 7 },
          { i: 's', x: 8, y: 7, w: 4, h: 6 },
        ],
        sm: [
          { i: 'c', x: 0, y: 0, w: 4, h: 13 },
          { i: 't', x: 0, y: 13, w: 4, h: 7 },
          { i: 'l', x: 0, y: 20, w: 4, h: 6 },
          { i: 'm', x: 0, y: 26, w: 4, h: 7 },
          { i: 's', x: 0, y: 33, w: 4, h: 6 },
        ],
      },
    };
    const normalized = normalizeLayout(saved, sizeOf);
    expect(normalized.widgets).toEqual(saved.widgets);
    expect(normalized.layouts.lg).toEqual(saved.layouts.lg);
    expect(normalized.layouts.sm).toEqual(saved.layouts.sm);
  });
});
