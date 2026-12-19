// What the search palette lists and how a query picks from it. Pure: the palette component feeds it
// the cached links, timetable, todos and memos of this browser.
import type { JumpTarget } from '../lib/jump.ts';
import type { Link, MemoSection, Timetable, TimetableSettings, Todo } from '../lib/model.ts';
import {
  DASHBOARD_HASH,
  HACKATHONS_HASH,
  hackathonsHash,
  MAIL_HASH,
  serverHash,
  START_HASH,
} from '../lib/route.ts';
import { courseIdOf, courseIdsFromEntries, readCourseIds } from '../widgets/eclassCourses.ts';

export type PaletteKind = 'page' | 'link' | 'course' | 'todo' | 'memo';

export type PaletteAction =
  | { kind: 'hash'; hash: string }
  | { kind: 'url'; url: string }
  | { kind: 'course'; id: string }
  | { kind: 'jump'; target: JumpTarget };

export interface PaletteItem {
  /** Unique among the items; the option's React key. */
  key: string;
  kind: PaletteKind;
  title: string;
  /** Second line of the option ('' for none). */
  detail: string;
  /** Searched besides title and detail, never shown (English page names, the full memo text). */
  extra: string;
  action: PaletteAction;
}

export const KIND_LABELS: Readonly<Record<PaletteKind, string>> = {
  page: '화면',
  link: '링크',
  course: 'eclass',
  todo: '할 일',
  memo: '메모',
};

/** Most options the list shows at once; a longer query narrows the rest. */
export const MAX_RESULTS = 50;

const PAGES: readonly { title: string; hash: string; extra: string }[] = [
  { title: '시작화면', hash: START_HASH, extra: 'start home' },
  { title: '대시보드', hash: DASHBOARD_HASH, extra: 'dashboard' },
  { title: '공모전', hash: HACKATHONS_HASH, extra: 'contests hackathons 신청 apply' },
  { title: '공모전 · 진행', hash: hackathonsHash('progress'), extra: 'contests hackathons progress' },
  { title: '공모전 · 확인 필요', hash: hackathonsHash('attention'), extra: 'contests hackathons attention' },
  { title: '메일', hash: MAIL_HASH, extra: 'mail inbox' },
  { title: '서버 상태 · ser8', hash: serverHash('ser8'), extra: 'server status' },
  { title: '서버 상태 · oracle', hash: serverHash('oracle'), extra: 'server status vm' },
  // The dashboard's old stocks address forwards to the stocks service.
  { title: '주식', hash: '#/stocks', extra: 'stocks' },
];

export interface PaletteSources {
  links: readonly Link[] | null;
  timetableSettings: TimetableSettings | null;
  timetable: Timetable | null;
  todos: readonly Todo[] | null;
  memos: readonly MemoSection[] | null;
}

function hostOf(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
}

/** Every item in list order: pages, links, eclass courses, open then done todos, memos. */
export function paletteItems(sources: PaletteSources): PaletteItem[] {
  const items: PaletteItem[] = PAGES.map((page) => ({
    key: `page:${page.hash}`,
    kind: 'page',
    title: page.title,
    detail: '',
    extra: page.extra,
    action: { kind: 'hash', hash: page.hash },
  }));

  for (const [index, link] of (sources.links ?? []).entries()) {
    items.push({
      key: `link:${index}`,
      kind: 'link',
      title: link.title || hostOf(link.url),
      detail: hostOf(link.url),
      extra: link.url,
      action: { kind: 'url', url: link.url },
    });
  }

  const semester = sources.timetableSettings?.semester ?? null;
  const timetable = sources.timetable;
  if (semester !== null && timetable !== null && timetable.semester === semester) {
    // Same precedence as the timetable widget: a hand-entered link overrides the automatic id.
    const ids = {
      ...courseIdsFromEntries(semester, timetable.entries),
      ...readCourseIds(sources.timetableSettings?.eclassCourses ?? {}, semester),
    };
    const professors = new Map<string, string>();
    for (const entry of timetable.entries) {
      if (entry.course !== '' && !professors.has(entry.course)) professors.set(entry.course, entry.professor);
    }
    for (const [course, professor] of professors) {
      const id = courseIdOf(ids, course);
      if (id === null) continue;
      items.push({
        key: `course:${course}`,
        kind: 'course',
        title: course,
        detail: professor === '' ? 'eclass 강의실' : `eclass 강의실 · ${professor}`,
        extra: '',
        action: { kind: 'course', id },
      });
    }
  }

  const todos = sources.todos ?? [];
  for (const todo of [...todos.filter((todo) => !todo.done), ...todos.filter((todo) => todo.done)]) {
    items.push({
      key: `todo:${todo.id}`,
      kind: 'todo',
      title: todo.title,
      detail: todo.done ? '완료' : '',
      extra: '',
      action: { kind: 'jump', target: { kind: 'todo', id: todo.id } },
    });
  }

  for (const memo of [...(sources.memos ?? [])].sort((a, b) => a.position - b.position)) {
    const firstLine = memo.body.split(/\r?\n/).map((line) => line.trim()).find((line) => line !== '') ?? '';
    items.push({
      key: `memo:${memo.id}`,
      kind: 'memo',
      title: memo.name,
      detail: firstLine,
      extra: memo.body,
      action: { kind: 'jump', target: { kind: 'memo', id: memo.id } },
    });
  }
  return items;
}

/** Case- and width-insensitive form for matching ('Ｇｉｔ' and 'git' match). */
function fold(text: string): string {
  return text.normalize('NFKC').toLowerCase();
}

/** 0: title starts with the query, 1: a title word does, 2: the title holds it, 3: only detail or extra do. */
function rank(item: PaletteItem, query: string): number {
  const title = fold(item.title);
  if (title.startsWith(query)) return 0;
  if (title.split(/[\s·\-_/.]+/).some((word) => word.startsWith(query))) return 1;
  return title.includes(query) ? 2 : 3;
}

/**
 * Items matching every word of the query in their title, detail or extra text, best matches first
 * (list order breaks ties). An empty query lists every item in list order. At most MAX_RESULTS.
 */
export function searchPalette(items: readonly PaletteItem[], query: string): PaletteItem[] {
  const folded = fold(query).trim();
  if (folded === '') return items.slice(0, MAX_RESULTS);
  const words = folded.split(/\s+/);
  const matches: { item: PaletteItem; rank: number; index: number }[] = [];
  for (const [index, item] of items.entries()) {
    const haystack = fold(`${item.title}\n${item.detail}\n${item.extra}`);
    if (words.every((word) => haystack.includes(word))) matches.push({ item, rank: rank(item, folded), index });
  }
  matches.sort((a, b) => a.rank - b.rank || a.index - b.index);
  return matches.slice(0, MAX_RESULTS).map((match) => match.item);
}

// ---- keyboard shortcuts ----

export type Shortcut = 'palette' | 'help';

/** The parts of a keydown event the shortcuts read; a DOM KeyboardEvent fits. */
export interface ShortcutKey {
  key: string;
  code: string;
  ctrlKey: boolean;
  metaKey: boolean;
  altKey: boolean;
  isComposing: boolean;
  target: EventTarget | null;
}

/** Input types that take no typed text; a shortcut pressed on them still counts. */
const NON_TEXT_INPUTS: Readonly<Record<string, true>> = {
  button: true, checkbox: true, color: true, file: true, image: true, radio: true, range: true, reset: true, submit: true,
};

/** Whether a key pressed on `target` goes into a text field (input, textarea, select, editable element). */
export function isTypingTarget(target: EventTarget | null): boolean {
  if (target === null || typeof target !== 'object') return false;
  const element = target as { tagName?: unknown; type?: unknown; isContentEditable?: unknown };
  if (element.isContentEditable === true) return true;
  const tag = typeof element.tagName === 'string' ? element.tagName.toUpperCase() : '';
  if (tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return tag === 'INPUT' && !(typeof element.type === 'string' && Object.hasOwn(NON_TEXT_INPUTS, element.type));
}

/**
 * The shortcut a keydown asks for: '/' or Ctrl/⌘+K opens the search palette, '?' the shortcut help.
 * Null while typing in a text field or composing (Korean input), or for any other key.
 */
export function shortcutOf(event: ShortcutKey): Shortcut | null {
  if (event.isComposing || event.altKey || isTypingTarget(event.target)) return null;
  const command = event.ctrlKey || event.metaKey;
  // code keeps Ctrl+K working on a Korean layout, where key is 'ㅏ'.
  if (command && (event.key.toLowerCase() === 'k' || event.code === 'KeyK')) return 'palette';
  if (command) return null;
  if (event.key === '/') return 'palette';
  if (event.key === '?') return 'help';
  return null;
}

/** Index of the option after an up or down arrow; wraps around at either end. Null for other keys. */
export function moveActive(key: string, active: number, count: number): number | null {
  if (count === 0) return null;
  if (key === 'ArrowDown') return (active + 1) % count;
  if (key === 'ArrowUp') return (active - 1 + count) % count;
  return null;
}
