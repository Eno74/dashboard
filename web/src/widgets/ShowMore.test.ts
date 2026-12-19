import { describe, expect, it } from 'vitest';
import { setShowsAll, showsAll } from './ShowMore.tsx';

describe('show more config', () => {
  it('opens and shortens one list and keeps the other config', () => {
    const opened = setShowsAll({ folder: 'all' }, 'mail', true);
    const both = setShowsAll(opened, 'todos', true);

    expect(showsAll(both, 'mail')).toBe(true);
    expect(showsAll(both, 'todos')).toBe(true);
    expect(setShowsAll(both, 'mail', false)).toEqual({ folder: 'all', showAll: ['todos'] });
    expect(setShowsAll(opened, 'mail', false)).toEqual({ folder: 'all' });
  });

  it('treats a malformed stored value as nothing opened', () => {
    expect(showsAll({ showAll: 'mail' }, 'mail')).toBe(false);
    expect(setShowsAll({ showAll: [3, 'mail', 'mail'] }, 'todos', true)).toEqual({ showAll: ['mail', 'todos'] });
  });
});
