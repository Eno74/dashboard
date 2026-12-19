import { useSyncExternalStore } from 'react';

// A request from the search palette to show one item in its dashboard widget. The palette sets it and
// moves to the dashboard; the widget that holds the item shows it and clears the request. Kept in memory
// only: a reload drops a jump nothing answered.

export type JumpKind = 'todo' | 'memo';

/** The widget type that shows each kind of jump; a folded one or a group holding it opens for the jump. */
export const JUMP_WIDGET_TYPES: Readonly<Record<JumpKind, string>> = { todo: 'todos', memo: 'memo' };

export interface JumpTarget {
  kind: JumpKind;
  id: number;
}

/** A jump no widget answered by then (the widget was removed) is dropped, so a later widget does not jump. */
const JUMP_TTL_MS = 5000;

let pending: JumpTarget | null = null;
const listeners = new Set<() => void>();

function notify(): void {
  for (const listener of listeners) listener();
}

export function requestJump(target: JumpTarget): void {
  pending = target;
  notify();
  setTimeout(() => finishJump(target), JUMP_TTL_MS);
}

/** Clears the request once a widget showed it; a newer request is kept. */
export function finishJump(target: JumpTarget): void {
  if (pending !== target) return;
  pending = null;
  notify();
}

function subscribe(listener: () => void): () => void {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

/** The pending jump to an item of `kind`, or null. */
export function useJump(kind: JumpKind): JumpTarget | null {
  return useSyncExternalStore(subscribe, () => (pending?.kind === kind ? pending : null));
}

/** The pending jump of any kind, for containers that must first show the widget holding it. */
export function usePendingJump(): JumpTarget | null {
  return useSyncExternalStore(subscribe, () => pending);
}

/** Scrolls an item's element to the middle of the screen and flashes it once. */
export function revealElement(element: Element): void {
  const reduced = matchMedia('(prefers-reduced-motion: reduce)').matches;
  element.scrollIntoView({ block: 'center', behavior: reduced ? 'auto' : 'smooth' });
  element.classList.remove('is-jumped');
  // Restart the flash when the same item is jumped to twice in a row.
  void (element as HTMLElement).offsetWidth;
  element.classList.add('is-jumped');
  element.addEventListener('animationend', () => element.classList.remove('is-jumped'), { once: true });
}
