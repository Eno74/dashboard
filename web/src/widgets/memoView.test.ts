import { describe, expect, it } from 'vitest';
import { clickRow, keepExisting, MEMO_LIST, memoPreview } from './memoView.ts';

describe('clickRow', () => {
  it('opens a row for reading and closes it on a second click', () => {
    const open = clickRow(MEMO_LIST, 3);
    expect(open).toEqual({ kind: 'read', id: 3 });
    expect(clickRow(open, 3)).toEqual(MEMO_LIST);
  });

  it('switches the open row to the clicked one', () => {
    expect(clickRow({ kind: 'read', id: 3 }, 5)).toEqual({ kind: 'read', id: 5 });
  });

  it('ignores row clicks while a section is being edited', () => {
    const editing = { kind: 'edit', id: 3 } as const;
    expect(clickRow(editing, 5)).toBe(editing);
    expect(clickRow(editing, 3)).toBe(editing);
  });
});

describe('keepExisting', () => {
  it('falls back to the list when the open section was deleted', () => {
    expect(keepExisting({ kind: 'read', id: 3 }, [1, 2])).toEqual(MEMO_LIST);
    expect(keepExisting({ kind: 'edit', id: 3 }, [1, 2])).toEqual(MEMO_LIST);
  });

  it('keeps a view whose section still exists', () => {
    const read = { kind: 'read', id: 2 } as const;
    expect(keepExisting(read, [1, 2])).toBe(read);
  });
});

describe('memoPreview', () => {
  it('keeps line breaks but drops blank lines and edge spaces', () => {
    expect(memoPreview('  - first\n\n- second  \r\n   \nthird')).toBe('- first\n- second\nthird');
  });

  it('is empty for a blank body', () => {
    expect(memoPreview(' \n\t\n')).toBe('');
  });
});
