/** What the memo widget shows: the list, one section opened for reading, or one being edited. */
export type MemoView = { kind: 'list' } | { kind: 'read'; id: number } | { kind: 'edit'; id: number };

export const MEMO_LIST: MemoView = { kind: 'list' };

/**
 * Clicking a row opens it for reading, or closes it when it is already open.
 * While a section is being edited, rows do nothing so unsaved input is kept.
 */
export function clickRow(view: MemoView, id: number): MemoView {
  if (view.kind === 'edit') return view;
  if (view.kind === 'read' && view.id === id) return MEMO_LIST;
  return { kind: 'read', id };
}

/** The view after a refresh: a section that no longer exists falls back to the list. */
export function keepExisting(view: MemoView, ids: readonly number[]): MemoView {
  return view.kind === 'list' || ids.includes(view.id) ? view : MEMO_LIST;
}

/** Body lines for the row preview: blank lines dropped, each line trimmed, line breaks kept. */
export function memoPreview(body: string): string {
  return body
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line !== '')
    .join('\n');
}
