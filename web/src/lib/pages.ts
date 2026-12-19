// Pure operations on the dashboard pages document (docs/data-model.md): tabs that each hold
// their own widgets and grid. A version 1 layout (one grid) is read as the first page as it is;
// the document is written as version 2 on the first change.
import { isRecord } from './guards.ts';
import {
  isPageGrid,
  normalizeLayout,
  removeWidget,
  removeWidgetIds,
  removeWidgetTypes,
  type SizeOf,
} from './layout.ts';
import type { DashboardPage, DashboardPages, GridItem, PageGrid, StoredDashboard, WidgetInstance } from './model.ts';

/** Id of the page a version 1 layout or the default dashboard becomes. */
export const FIRST_PAGE_ID = 'main';
/** Tab label of that page. */
export const FIRST_PAGE_NAME = '기본';
/** Longest page name in characters. */
export const PAGE_NAME_MAX = 20;

function isDashboardPage(value: unknown): value is DashboardPage {
  return isRecord(value) && typeof value.id === 'string' && value.id !== '' && typeof value.name === 'string' && isPageGrid(value);
}

/** Shape check for a stored version 2 document: at least one well-formed page, page ids unique. */
export function isDashboardPages(value: unknown): value is DashboardPages {
  if (!isRecord(value) || value.version !== 2 || typeof value.active !== 'string') return false;
  const { pages } = value;
  if (!Array.isArray(pages) || pages.length === 0 || !pages.every(isDashboardPage)) return false;
  return new Set(pages.map((page) => page.id)).size === pages.length;
}

/** The pages of a stored document; a version 1 layout becomes the first page with its widgets and positions as they are. */
export function pagesOf(stored: StoredDashboard): DashboardPages {
  if (stored.version === 2) return stored;
  const page: DashboardPage = { id: FIRST_PAGE_ID, name: FIRST_PAGE_NAME, widgets: stored.widgets, layouts: stored.layouts };
  return { version: 2, pages: [page], active: FIRST_PAGE_ID };
}

/** Every widget on every page, in tab order. */
export function allWidgets(stored: StoredDashboard): WidgetInstance[] {
  return stored.version === 2 ? stored.pages.flatMap((page) => page.widgets) : stored.widgets;
}

/** The page shown: the active one, or the first when the active id is unknown. */
export function activePage(doc: DashboardPages): DashboardPage {
  return doc.pages.find((page) => page.id === doc.active) ?? (doc.pages[0] as DashboardPage);
}

/** A page name as typed, trimmed and cut to PAGE_NAME_MAX characters; null when nothing is left. */
export function pageName(raw: string): string | null {
  const name = Array.from(raw.trim()).slice(0, PAGE_NAME_MAX).join('').trim();
  return name === '' ? null : name;
}

/**
 * The document every view reads: retired widget kinds dropped, a widget repeated from an earlier
 * page dropped (ids stay unique across pages), a blank or over-long name replaced, and every page's
 * grid normalized (normalizeLayout).
 */
export function normalizePages(doc: DashboardPages, retired: Readonly<Record<string, true>>, sizeOf: SizeOf): DashboardPages {
  const seen = new Set<string>();
  const pages = doc.pages.map((page, index) => {
    const repeated = new Set(page.widgets.filter((widget) => seen.has(widget.id)).map((widget) => widget.id));
    for (const widget of page.widgets) seen.add(widget.id);
    const grid = removeWidgetTypes(removeWidgetIds(page, repeated), retired);
    return normalizeLayout({ ...grid, name: pageName(page.name) ?? `페이지 ${index + 1}` }, sizeOf);
  });
  return { version: 2, pages, active: activePage(doc).id };
}

/** Changes one page; returns the same document when no page has this id. */
export function updatePage(doc: DashboardPages, id: string, update: (page: DashboardPage) => DashboardPage): DashboardPages {
  if (!doc.pages.some((page) => page.id === id)) return doc;
  return { ...doc, pages: doc.pages.map((page) => (page.id === id ? update(page) : page)) };
}

export function selectPage(doc: DashboardPages, id: string): DashboardPages {
  return doc.pages.some((page) => page.id === id) ? { ...doc, active: id } : doc;
}

/** Appends an empty page and shows it. */
export function addPage(doc: DashboardPages, id: string, name: string): DashboardPages {
  return { ...doc, pages: [...doc.pages, { id, name, widgets: [], layouts: {} }], active: id };
}

export function renamePage(doc: DashboardPages, id: string, name: string): DashboardPages {
  return updatePage(doc, id, (page) => ({ ...page, name }));
}

/** Moves a page `delta` places along the tabs, stopping at either end. */
export function movePage(doc: DashboardPages, id: string, delta: number): DashboardPages {
  const from = doc.pages.findIndex((page) => page.id === id);
  if (from < 0) return doc;
  const to = Math.max(0, Math.min(doc.pages.length - 1, from + delta));
  if (to === from) return doc;
  const pages = [...doc.pages];
  const [moved] = pages.splice(from, 1);
  if (moved !== undefined) pages.splice(to, 0, moved);
  return { ...doc, pages };
}

/**
 * Removes a page with its widgets; the last page stays. When it was shown, its right neighbour
 * (or the new last page) is shown instead.
 */
export function removePage(doc: DashboardPages, id: string): DashboardPages {
  const index = doc.pages.findIndex((page) => page.id === id);
  if (index < 0 || doc.pages.length === 1) return doc;
  const pages = doc.pages.filter((page) => page.id !== id);
  const shown = activePage(doc).id;
  const active = shown === id ? (pages[Math.min(index, pages.length - 1)] as DashboardPage).id : shown;
  return { ...doc, pages, active };
}

/**
 * Moves a widget, config included, to the bottom of another page. It keeps its size in every
 * breakpoint the target page has saved (every breakpoint when the target is empty); the target
 * derives the rest. The shown page does not change.
 */
export function moveWidgetToPage(doc: DashboardPages, widgetId: string, toPageId: string, sizeOf: SizeOf): DashboardPages {
  const source = doc.pages.find((page) => page.widgets.some((widget) => widget.id === widgetId));
  const target = doc.pages.find((page) => page.id === toPageId);
  const widget = source?.widgets.find((candidate) => candidate.id === widgetId);
  if (source === undefined || target === undefined || widget === undefined || source.id === target.id) return doc;
  const layouts: Record<string, GridItem[]> = { ...target.layouts };
  for (const [name, items] of Object.entries(source.layouts)) {
    const item = items.find((candidate) => candidate.i === widgetId);
    const kept = target.layouts[name] ?? (target.widgets.length === 0 ? [] : undefined);
    if (item === undefined || kept === undefined) continue;
    const bottom = kept.reduce((max, other) => Math.max(max, other.y + other.h), 0);
    layouts[name] = [...kept, { ...item, y: bottom }];
  }
  const moved: PageGrid = { widgets: [...target.widgets, widget], layouts };
  return {
    ...doc,
    pages: doc.pages.map((page) => {
      if (page.id === source.id) return removeWidget(page, widgetId);
      if (page.id === target.id) return normalizeLayout({ ...page, ...moved }, sizeOf);
      return page;
    }),
  };
}
