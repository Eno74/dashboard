import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { memoryStorage } from '../test/memoryStorage.ts';
import { layoutStoreFor } from './cache.ts';
import { normalizeLayout } from './layout.ts';
import type { DashboardLayout, DashboardPages, WidgetInstance } from './model.ts';
import {
  activePage,
  addPage,
  allWidgets,
  FIRST_PAGE_ID,
  FIRST_PAGE_NAME,
  isDashboardPages,
  movePage,
  moveWidgetToPage,
  normalizePages,
  pageName,
  pagesOf,
  removePage,
  renamePage,
  selectPage,
} from './pages.ts';

const sizeOf = () => ({ w: 4, h: 2 });
const widget = (id: string, type = 'x', config: Record<string, unknown> = {}): WidgetInstance => ({ id, type, config });

/** A version 1 layout as saved before pages: a folded, configured widget and positions in two breakpoints. */
const saved: DashboardLayout = {
  version: 1,
  widgets: [widget('a', 'memo', { collapsed: true }), widget('b', 'meals', { dorm: 'surim' }), widget('old', 'school')],
  layouts: {
    lg: [{ i: 'a', x: 0, y: 0, w: 6, h: 5 }, { i: 'b', x: 6, y: 0, w: 6, h: 3 }, { i: 'old', x: 0, y: 5, w: 4, h: 2 }],
    sm: [{ i: 'b', x: 0, y: 0, w: 4, h: 3 }, { i: 'a', x: 0, y: 3, w: 4, h: 5 }, { i: 'old', x: 0, y: 8, w: 4, h: 2 }],
  },
};

function twoPages(): DashboardPages {
  return addPage(normalizePages(pagesOf(saved), { school: true }, sizeOf), 'p2', '서버');
}

describe('migration from a version 1 layout', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', memoryStorage());
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('reads the stored single grid as the first page, every widget, config and position kept', () => {
    localStorage.setItem('dashboard:layout:5', JSON.stringify(saved));
    const stored = layoutStoreFor(5).get();
    expect(stored).toEqual(saved);
    const doc = normalizePages(pagesOf(stored as DashboardLayout), { school: true }, sizeOf);
    expect(doc.pages).toHaveLength(1);
    const page = activePage(doc);
    expect(page).toMatchObject({ id: FIRST_PAGE_ID, name: FIRST_PAGE_NAME });
    const expected = normalizeLayout({ widgets: saved.widgets.slice(0, 2), layouts: {
      lg: saved.layouts.lg?.slice(0, 2) ?? [],
      sm: saved.layouts.sm?.slice(0, 2) ?? [],
    } }, sizeOf);
    expect(page.widgets).toEqual(expected.widgets);
    expect(page.layouts).toEqual(expected.layouts);
    expect(page.layouts.lg).toEqual(saved.layouts.lg?.slice(0, 2));
    expect(page.layouts.sm).toEqual(saved.layouts.sm?.slice(0, 2));
  });

  it('leaves the stored layout untouched until a change, then writes pages that read back the same', () => {
    const raw = JSON.stringify(saved);
    localStorage.setItem('dashboard:layout:5', raw);
    const store = layoutStoreFor(5);
    const doc = normalizePages(pagesOf(store.get() as DashboardLayout), {}, sizeOf);
    expect(localStorage.getItem(store.key)).toBe(raw);

    expect(store.set(addPage(doc, 'p2', '돈'))).toBe(true);
    const written: unknown = JSON.parse(localStorage.getItem(store.key) ?? 'null');
    expect(isDashboardPages(written)).toBe(true);
    const back = store.get();
    expect(back?.version).toBe(2);
    const first = (back as DashboardPages).pages[0];
    expect(first).toEqual(doc.pages[0]);
    expect(allWidgets(back as DashboardPages)).toEqual(saved.widgets);
  });

  it('drops a stored document of neither shape', () => {
    localStorage.setItem('dashboard:layout:5', JSON.stringify({ version: 2, pages: [], active: 'main' }));
    expect(layoutStoreFor(5).get()).toBeNull();
  });
});

describe('isDashboardPages', () => {
  it('needs a page and unique page ids', () => {
    const doc = twoPages();
    expect(isDashboardPages(doc)).toBe(true);
    expect(isDashboardPages({ ...doc, pages: [] })).toBe(false);
    expect(isDashboardPages({ ...doc, pages: [doc.pages[0], doc.pages[0]] })).toBe(false);
    expect(isDashboardPages({ ...doc, pages: [{ ...doc.pages[0], id: '' }] })).toBe(false);
    expect(isDashboardPages({ ...doc, version: 1 })).toBe(false);
  });
});

describe('normalizePages', () => {
  it('drops a widget repeated from an earlier page, fixes blank names and an unknown active page', () => {
    const doc: DashboardPages = {
      version: 2,
      active: 'gone',
      pages: [
        { id: 'p1', name: '학교', widgets: [widget('a')], layouts: {} },
        { id: 'p2', name: '  ', widgets: [widget('a'), widget('b')], layouts: { lg: [{ i: 'a', x: 0, y: 0, w: 4, h: 2 }] } },
      ],
    };
    const next = normalizePages(doc, {}, sizeOf);
    expect(next.active).toBe('p1');
    expect(next.pages[1]?.name).toBe('페이지 2');
    expect(next.pages[1]?.widgets.map((w) => w.id)).toEqual(['b']);
    expect(next.pages[1]?.layouts.lg?.map((item) => item.i)).toEqual(['b']);
  });
});

describe('page operations', () => {
  it('adds and shows a page, renames, selects and reorders', () => {
    let doc = twoPages();
    expect(doc.active).toBe('p2');
    doc = renamePage(doc, 'p2', '돈');
    expect(doc.pages.map((page) => page.name)).toEqual([FIRST_PAGE_NAME, '돈']);
    doc = selectPage(doc, FIRST_PAGE_ID);
    expect(activePage(doc).id).toBe(FIRST_PAGE_ID);
    expect(selectPage(doc, 'nope')).toBe(doc);
    doc = movePage(doc, 'p2', -1);
    expect(doc.pages.map((page) => page.id)).toEqual(['p2', FIRST_PAGE_ID]);
    expect(movePage(doc, 'p2', -1)).toBe(doc);
  });

  it('removes a page with its widgets, never the last one, and shows the neighbour', () => {
    let doc = addPage(twoPages(), 'p3', '돈');
    doc = selectPage(doc, 'p2');
    doc = removePage(doc, 'p2');
    expect(doc.pages.map((page) => page.id)).toEqual([FIRST_PAGE_ID, 'p3']);
    expect(doc.active).toBe('p3');
    doc = removePage(doc, 'p3');
    expect(doc.active).toBe(FIRST_PAGE_ID);
    expect(removePage(doc, FIRST_PAGE_ID)).toBe(doc);
  });

  it('moves a widget with its config and sizes to another page, below what is there', () => {
    let doc = twoPages();
    doc = moveWidgetToPage(doc, 'b', 'p2', sizeOf);
    const [first, second] = doc.pages;
    expect(first?.widgets.map((w) => w.id)).toEqual(['a']);
    expect(Object.values(first?.layouts ?? {}).flat().some((item) => item.i === 'b')).toBe(false);
    expect(second?.widgets).toEqual([widget('b', 'meals', { dorm: 'surim' })]);
    // An empty page takes the widget's saved breakpoints as they were, at the top.
    expect(second?.layouts.lg).toEqual([{ i: 'b', x: 6, y: 0, w: 6, h: 3 }]);
    expect(second?.layouts.sm).toEqual([{ i: 'b', x: 0, y: 0, w: 4, h: 3 }]);
    // The shown page stays.
    expect(doc.active).toBe('p2');

    doc = moveWidgetToPage(doc, 'a', 'p2', sizeOf);
    expect(doc.pages[1]?.layouts.lg).toEqual([{ i: 'b', x: 6, y: 0, w: 6, h: 3 }, { i: 'a', x: 0, y: 3, w: 6, h: 5 }]);
    expect(doc.pages[0]?.widgets).toEqual([]);
    expect(moveWidgetToPage(doc, 'a', 'p2', sizeOf)).toBe(doc);
    expect(moveWidgetToPage(doc, 'a', 'nope', sizeOf)).toBe(doc);
  });
});

describe('pageName', () => {
  it('trims, cuts long names and refuses blank ones', () => {
    expect(pageName('  학교 ')).toBe('학교');
    expect(pageName('   ')).toBeNull();
    expect(pageName('가'.repeat(30))).toBe('가'.repeat(20));
  });
});
