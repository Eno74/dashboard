import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { putLayout } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { addWidget, normalizeLayout, removeWidget, setGrid, setWidgetConfig } from '../lib/layout.ts';
import type { DashboardLayout, GridItem } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { createInstance, defaultLayout, sizeOf, type WidgetDefinition } from '../widgets/registry.ts';
import { errorMessage, type SaveState } from '../widgets/SaveStatus.tsx';

/** A change waits briefly so a drag or typing burst becomes one PUT. */
const SAVE_DELAY_MS = 500;

export type LayoutSaveState = SaveState | { kind: 'pending' };

/**
 * The dashboard layout. What is shown is the local draft while there are
 * changes the server does not have confirmed, otherwise the cached copy, and
 * the default layout when neither exists. Changes are saved to the server after
 * a short delay; a failed save keeps the draft and can be retried, and is never
 * reported as saved. After a save the cache is re-fetched.
 */
export function useDashboardLayout() {
  const cached = useCached(caches.layout);
  const fallback = useMemo(defaultLayout, []);
  const [draft, setDraft] = useState<DashboardLayout | null>(null);
  const [state, setState] = useState<LayoutSaveState>({ kind: 'idle' });

  const latest = useRef<DashboardLayout | null>(null);
  const timer = useRef<number | undefined>(undefined);
  const inFlight = useRef(false);
  /** Counts changes; savedVersion is the count the server last accepted. */
  const version = useRef(0);
  const savedVersion = useRef(0);

  const layout = useMemo(
    () => normalizeLayout(draft ?? cached.data ?? fallback, sizeOf),
    [draft, cached.data, fallback],
  );
  const current = useRef(layout);
  current.current = layout;

  useEffect(() => {
    void requestRefresh('layout');
  }, []);

  // Once the cache holds a fresh copy and nothing is unsaved, show the cache again.
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs on every successful refresh of the cache
  useEffect(() => {
    if (version.current !== savedVersion.current) return;
    latest.current = null;
    setDraft(null);
  }, [cached.fetchedAt]);

  const flush = useCallback(async (): Promise<void> => {
    window.clearTimeout(timer.current);
    const snapshot = latest.current;
    if (snapshot === null || inFlight.current) return;
    inFlight.current = true;
    const saving = version.current;
    setState({ kind: 'saving' });
    try {
      await putLayout(snapshot);
    } catch (err) {
      inFlight.current = false;
      setState({ kind: 'failed', message: errorMessage(err) });
      return;
    }
    savedVersion.current = saving;
    inFlight.current = false;
    if (version.current !== saving) {
      // Changed while saving: save the newer draft next.
      setState({ kind: 'pending' });
      void flush();
      return;
    }
    const refreshed = await requestRefresh('layout');
    setState((now) =>
      version.current !== saving || now.kind === 'pending'
        ? { kind: 'pending' }
        : { kind: refreshed ? 'saved' : 'saved-not-refreshed' },
    );
  }, []);

  const change = useCallback(
    (update: (layout: DashboardLayout) => DashboardLayout) => {
      const next = update(current.current);
      current.current = next;
      latest.current = next;
      version.current += 1;
      setDraft(next);
      setState({ kind: 'pending' });
      window.clearTimeout(timer.current);
      timer.current = window.setTimeout(() => void flush(), SAVE_DELAY_MS);
    },
    [flush],
  );

  // Leaving with unsaved changes would lose them.
  const unsaved = state.kind === 'pending' || state.kind === 'saving' || state.kind === 'failed';
  useEffect(() => {
    if (!unsaved) return;
    const warn = (event: BeforeUnloadEvent) => event.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [unsaved]);

  return {
    /** The cached layout document; its data is null until the server has one. */
    cached,
    layout,
    state,
    retry: flush,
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
