import { useSyncExternalStore } from 'react';
import type { Store } from './store.ts';

/** The current value of a store. Re-renders when this tab or another tab writes it. */
export function useStore<T>(store: Store<T>): T {
  return useSyncExternalStore(store.subscribe, store.get);
}

/**
 * The cached copy of one source. Unlike a storage read it is available on the
 * first render, so a start screen shows the last cached data immediately.
 */
export const useCached = useStore;
