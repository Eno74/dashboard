import { useMemo, useRef, useState } from 'react';
import { layoutStoreFor } from '../lib/cache.ts';
import { newId } from '../lib/id.ts';
import { addWidget, removeWidget, setGrid, setWidgetConfig } from '../lib/layout.ts';
import type { DashboardPage, DashboardPages, GridItem, StoredDashboard } from '../lib/model.ts';
import {
  activePage,
  addPage,
  moveWidgetToPage,
  movePage,
  normalizePages,
  pagesOf,
  removePage,
  renamePage,
  selectPage,
  updatePage,
} from '../lib/pages.ts';
import type { Store } from '../lib/store.ts';
import { useStore } from '../lib/useCached.ts';
import { createInstance, defaultLayout, RETIRED_WIDGET_TYPES, sizeOf, type WidgetDefinition } from '../widgets/registry.ts';

const emptyLayoutStore: Store<StoredDashboard | null> = {
  key: '',
  get: () => null,
  set: () => false,
  subscribe: () => () => {},
};

/**
 * The account's dashboard pages in this browser.
 * Each account and device keeps its own pages, arrangement and widget settings; the default
 * dashboard (one page) applies until something is changed. A change is written at once. When the
 * browser refuses to store it, the change still applies to this tab and `unsaved` reports it.
 */
export function useDashboardLayout(accountId: number | null) {
  const layoutStore = accountId === null ? emptyLayoutStore : layoutStoreFor(accountId);
  const stored = useStore(layoutStore);
  const fallback = useMemo(() => pagesOf(defaultLayout()), []);
  const [unsaved, setUnsaved] = useState(false);

  const doc = useMemo(
    () => normalizePages(stored === null ? fallback : pagesOf(stored), RETIRED_WIDGET_TYPES, sizeOf),
    [stored, fallback],
  );
  const page = activePage(doc);
  const current = useRef(doc);
  current.current = doc;

  function change(update: (doc: DashboardPages) => DashboardPages) {
    const next = update(current.current);
    if (next === current.current) return;
    current.current = next;
    setUnsaved(!layoutStore.set(next));
  }
  /** Changes the shown page. */
  function changePage(update: (page: DashboardPage) => DashboardPage) {
    change((d) => updatePage(d, activePage(d).id, update));
  }

  return {
    pages: doc.pages,
    /** The page shown; its widgets and positions are the grid. */
    page,
    /** True when the last change could not be stored in this browser. */
    unsaved,
    add: (definition: WidgetDefinition) => changePage((p) => addWidget(p, createInstance(definition), sizeOf)),
    remove: (id: string) => changePage((p) => removeWidget(p, id)),
    setConfig: (id: string, config: Record<string, unknown>) => changePage((p) => setWidgetConfig(p, id, config)),
    /** Records the positions the grid reported; identical positions are not a change. */
    setPositions: (breakpoint: string, items: readonly GridItem[]) => {
      const shown = activePage(current.current);
      const before = shown.layouts[breakpoint] ?? [];
      const next = setGrid(shown, breakpoint, items);
      const after = next.layouts[breakpoint] ?? [];
      const unchanged =
        before.length === after.length &&
        after.every((item) => {
          const old = before.find((candidate) => candidate.i === item.i);
          return old !== undefined && old.x === item.x && old.y === item.y && old.w === item.w && old.h === item.h;
        });
      if (!unchanged) changePage(() => next);
    },
    selectPage: (id: string) => change((d) => selectPage(d, id)),
    /** Adds an empty page, shows it and returns its id. */
    addPage: (name: string) => {
      const id = newId();
      change((d) => addPage(d, id, name));
      return id;
    },
    renamePage: (id: string, name: string) => change((d) => renamePage(d, id, name)),
    movePage: (id: string, delta: number) => change((d) => movePage(d, id, delta)),
    removePage: (id: string) => change((d) => removePage(d, id)),
    /** Moves a widget of the shown page to the bottom of another page. */
    moveWidget: (widgetId: string, pageId: string) => change((d) => moveWidgetToPage(d, widgetId, pageId, sizeOf)),
  };
}
