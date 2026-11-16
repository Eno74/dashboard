import { useMemo, useRef, useState } from 'react';
import { layoutStoreFor } from '../lib/cache.ts';
import { addWidget, normalizeLayout, removeWidget, removeWidgetTypes, setGrid, setWidgetConfig } from '../lib/layout.ts';
import type { DashboardLayout, GridItem } from '../lib/model.ts';
import type { Store } from '../lib/store.ts';
import { useStore } from '../lib/useCached.ts';
import { createInstance, defaultLayout, RETIRED_WIDGET_TYPES, sizeOf, type WidgetDefinition } from '../widgets/registry.ts';

const emptyLayoutStore: Store<DashboardLayout | null> = {
  key: '',
  get: () => null,
  set: () => false,
  subscribe: () => () => {},
};

/**
 * The account's dashboard layout in this browser.
 * Each account and device keeps its own arrangement and widget settings; the default layout
 * applies until something is changed. A change is written at once. When the
 * browser refuses to store it, the change still applies to this tab and
 * `unsaved` reports it.
 */
export function useDashboardLayout(accountId: number | null) {
  const layoutStore = accountId === null ? emptyLayoutStore : layoutStoreFor(accountId);
  const stored = useStore(layoutStore);
  const fallback = useMemo(defaultLayout, []);
  const [unsaved, setUnsaved] = useState(false);

  const layout = useMemo(
    () => normalizeLayout(removeWidgetTypes(stored ?? fallback, RETIRED_WIDGET_TYPES), sizeOf),
    [stored, fallback],
  );
  const current = useRef(layout);
  current.current = layout;

  function change(update: (layout: DashboardLayout) => DashboardLayout) {
    const next = update(current.current);
    current.current = next;
    setUnsaved(!layoutStore.set(next));
  }

  return {
    layout,
    /** True when the last change could not be stored in this browser. */
    unsaved,
    add: (definition: WidgetDefinition) => change((l) => addWidget(l, createInstance(definition), sizeOf)),
    remove: (id: string) => change((l) => removeWidget(l, id)),
    setConfig: (id: string, config: Record<string, unknown>) => change((l) => setWidgetConfig(l, id, config)),
    /** Records the positions the grid reported; identical positions are not a change. */
    setPositions: (breakpoint: string, items: readonly GridItem[]) => {
      const before = current.current.layouts[breakpoint] ?? [];
      const next = setGrid(current.current, breakpoint, items);
      const after = next.layouts[breakpoint] ?? [];
      const unchanged =
        before.length === after.length &&
        after.every((item) => {
          const old = before.find((candidate) => candidate.i === item.i);
          return old !== undefined && old.x === item.x && old.y === item.y && old.w === item.w && old.h === item.h;
        });
      if (!unchanged) change(() => next);
    },
  };
}
