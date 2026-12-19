import { describe, expect, it } from 'vitest';
import type { PaletteSources } from './paletteItems.ts';
import { isTypingTarget, MAX_RESULTS, moveActive, paletteItems, searchPalette, shortcutOf } from './paletteItems.ts';

const NONE: PaletteSources = { links: null, timetableSettings: null, timetable: null, todos: null, memos: null };

const SOURCES: PaletteSources = {
  links: [
    { title: 'GitHub', url: 'https://github.com/', home: true, monitor: true },
    { title: '', url: 'https://news.example.org/today', home: false, monitor: true },
  ],
  timetableSettings: { semester: '2026-2', eclassCourses: { '2026-2': { 운영체제: 'A2026399999900001' } } },
  timetable: {
    semester: '2026-2',
    entries: [
      { course: '자료구조', day: 1, start: '09:00', end: '10:30', room: '', professor: '김교수', subjectCode: '109004', section: '11002' },
      { course: '자료구조', day: 3, start: '09:00', end: '10:30', room: '', professor: '김교수', subjectCode: '109004', section: '11002' },
      { course: '운영체제', day: 2, start: '13:00', end: '14:30', room: '', professor: '', subjectCode: '', section: '' },
      { course: '체육', day: 4, start: '13:00', end: '14:30', room: '', professor: '', subjectCode: '', section: '' },
    ],
  },
  todos: [
    { id: 1, title: '과제 제출', done: true },
    { id: 2, title: '장보기', done: false },
  ],
  memos: [
    { id: 7, name: '여행', body: '\n  여권 챙기기\n숙소 예약', position: 1, updatedAt: '' },
    { id: 8, name: '독서', body: '', position: 0, updatedAt: '' },
  ],
};

describe('paletteItems', () => {
  it('lists pages without any cached data', () => {
    const items = paletteItems(NONE);
    expect(items.every((item) => item.kind === 'page')).toBe(true);
    expect(items.find((item) => item.title === '메일')?.action).toEqual({ kind: 'hash', hash: '#/mail' });
  });

  it('turns links, linked courses, todos and memos into actions', () => {
    const items = paletteItems(SOURCES).filter((item) => item.kind !== 'page');
    expect(items.map((item) => [item.kind, item.title, item.detail])).toEqual([
      ['link', 'GitHub', 'github.com'],
      ['link', 'news.example.org', 'news.example.org'],
      ['course', '자료구조', 'eclass 강의실 · 김교수'],
      ['course', '운영체제', 'eclass 강의실'],
      ['todo', '장보기', ''],
      ['todo', '과제 제출', '완료'],
      ['memo', '독서', ''],
      ['memo', '여행', '여권 챙기기'],
    ]);
    expect(items[0]?.action).toEqual({ kind: 'url', url: 'https://github.com/' });
    expect(items[2]?.action).toEqual({ kind: 'course', id: 'A2026310900411002' });
    expect(items[3]?.action).toEqual({ kind: 'course', id: 'A2026399999900001' });
    expect(items[4]?.action).toEqual({ kind: 'jump', target: { kind: 'todo', id: 2 } });
    expect(items[7]?.action).toEqual({ kind: 'jump', target: { kind: 'memo', id: 7 } });
  });

  it('skips courses of a timetable cached for another semester', () => {
    const timetable = { semester: '2026-1', entries: SOURCES.timetable?.entries ?? [] };
    const items = paletteItems({ ...SOURCES, timetable });
    expect(items.some((item) => item.kind === 'course')).toBe(false);
  });
});

describe('searchPalette', () => {
  const items = paletteItems(SOURCES);

  it('lists everything in list order for an empty query', () => {
    expect(searchPalette(items, '  ')).toEqual(items);
  });

  it('matches case- and width-insensitively and ranks title starts first', () => {
    expect(searchPalette(items, 'ＧＩＴ').map((item) => item.title)).toEqual(['GitHub']);
    // '공모전' pages start with the query; nothing else holds it.
    expect(searchPalette(items, '공모전').map((item) => item.title)).toEqual(['공모전', '공모전 · 진행', '공모전 · 확인 필요']);
  });

  it('needs every word, searching details and hidden text too', () => {
    expect(searchPalette(items, '숙소').map((item) => item.title)).toEqual(['여행']);
    expect(searchPalette(items, 'server oracle').map((item) => item.title)).toEqual(['서버 상태 · oracle']);
    expect(searchPalette(items, '김교수 자료').map((item) => item.title)).toEqual(['자료구조']);
  });

  it('puts title matches ahead of detail-only ones', () => {
    const list = paletteItems({ ...NONE, links: [
      { title: 'Docs', url: 'https://mail.example.com/docs', home: false, monitor: true },
      { title: 'Mailbox', url: 'https://example.com', home: false, monitor: true },
    ] });
    expect(searchPalette(list, 'mail').map((item) => item.title)).toEqual(['Mailbox', '메일', 'Docs']);
  });

  it('caps the list', () => {
    const many = paletteItems({ ...NONE, todos: Array.from({ length: 80 }, (_, id) => ({ id, title: `t${id}`, done: false })) });
    expect(searchPalette(many, 't')).toHaveLength(MAX_RESULTS);
  });
});

describe('shortcutOf', () => {
  const key = (key: string, extra: Partial<Parameters<typeof shortcutOf>[0]> = {}) =>
    shortcutOf({ key, code: '', ctrlKey: false, metaKey: false, altKey: false, isComposing: false, target: null, ...extra });

  it('opens the palette with / and Ctrl/⌘+K, the help with ?', () => {
    expect(key('/')).toBe('palette');
    expect(key('k', { ctrlKey: true })).toBe('palette');
    expect(key('K', { metaKey: true })).toBe('palette');
    // Korean layout: the key is the jamo, the code still KeyK.
    expect(key('ㅏ', { ctrlKey: true, code: 'KeyK' })).toBe('palette');
    expect(key('?')).toBe('help');
  });

  it('ignores other keys and modified ones', () => {
    expect(key('k')).toBeNull();
    expect(key('/', { ctrlKey: true })).toBeNull();
    expect(key('/', { altKey: true })).toBeNull();
    expect(key('/', { isComposing: true })).toBeNull();
  });

  it('ignores keys typed into text fields but not on other controls', () => {
    for (const target of [
      { tagName: 'INPUT', type: 'text' },
      { tagName: 'INPUT', type: 'search' },
      { tagName: 'TEXTAREA' },
      { tagName: 'SELECT' },
      { tagName: 'DIV', isContentEditable: true },
    ]) {
      expect(key('/', { target: target as unknown as EventTarget })).toBeNull();
      expect(key('k', { ctrlKey: true, target: target as unknown as EventTarget })).toBeNull();
    }
    expect(key('/', { target: { tagName: 'INPUT', type: 'checkbox' } as unknown as EventTarget })).toBe('palette');
    expect(key('?', { target: { tagName: 'BUTTON' } as unknown as EventTarget })).toBe('help');
  });

  it('treats an input without a type as text', () => {
    expect(isTypingTarget({ tagName: 'input' } as unknown as EventTarget)).toBe(true);
  });
});

describe('moveActive', () => {
  it('wraps around at both ends', () => {
    expect(moveActive('ArrowDown', 2, 3)).toBe(0);
    expect(moveActive('ArrowUp', 0, 3)).toBe(2);
    expect(moveActive('ArrowDown', 0, 0)).toBeNull();
    expect(moveActive('Enter', 0, 3)).toBeNull();
  });
});
