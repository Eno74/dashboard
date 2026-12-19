import { describe, expect, it } from 'vitest';
import { addTab, groupConfigOf, moveTab, removeTab, setTabConfig } from './group.ts';

const mail = { id: 'm', type: 'mail', config: { folder: 'all' } };
const todos = { id: 't', type: 'todos', config: {} };
const memo = { id: 'n', type: 'memo', config: {} };

describe('groupConfigOf', () => {
  it('keeps valid tabs and the remembered tab', () => {
    expect(groupConfigOf({ tabs: [mail, todos], active: 't' }, {})).toEqual({ tabs: [mail, todos], active: 't' });
  });

  it('drops nested groups, retired kinds, repeated ids and malformed tabs', () => {
    const config = {
      tabs: [mail, { id: 'g', type: 'group', config: {} }, { id: 's', type: 'school', config: {} }, { ...mail }, { id: 1 }, 'x'],
      active: 'g',
    };
    expect(groupConfigOf(config, { school: true })).toEqual({ tabs: [mail], active: 'm' });
  });

  it('starts empty for a new group or a malformed config', () => {
    expect(groupConfigOf({}, {})).toEqual({ tabs: [], active: null });
    expect(groupConfigOf({ tabs: 'mail' }, {})).toEqual({ tabs: [], active: null });
  });
});

describe('group tabs', () => {
  const group = { tabs: [mail, todos, memo], active: 't' };

  it('shows the neighbour when the shown tab is removed', () => {
    expect(removeTab(group, 't')).toEqual({ tabs: [mail, memo], active: 'n' });
    expect(removeTab({ ...group, active: 'n' }, 'n')).toEqual({ tabs: [mail, todos], active: 't' });
    expect(removeTab({ tabs: [mail], active: 'm' }, 'm')).toEqual({ tabs: [], active: null });
    expect(removeTab(group, 'm').active).toBe('t');
  });

  it('moves a tab and stops at the ends', () => {
    expect(moveTab(group, 'n', -1).tabs).toEqual([mail, memo, todos]);
    expect(moveTab(group, 'm', -1)).toBe(group);
    expect(moveTab(group, 'm', 5).tabs).toEqual([todos, memo, mail]);
  });

  it('shows an added tab and keeps each tab its own config', () => {
    const added = addTab(group, { id: 'c', type: 'crypto', config: {} });
    expect(added.active).toBe('c');
    const changed = setTabConfig(added, 'm', { folder: 'work' });
    expect(changed.tabs.find((tab) => tab.id === 'm')?.config).toEqual({ folder: 'work' });
    expect(changed.tabs.find((tab) => tab.id === 't')?.config).toEqual({});
  });
});
