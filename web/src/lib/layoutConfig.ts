// Where every card sits: which cards each page shows, in what order and size.
// Moving, resizing, removing a card or adding a planned placeholder is an edit
// to this file only. docs/features.md '배치와 위젯 자리' explains each step.

/** A feature that is not built yet: a dashed card with its name, a short note and its issue. */
export interface PlannedSlot {
  planned: string;
  note: string;
  /** Issue number in github.com/Eno74/dashboard. */
  issue?: number;
  /** Position once the page is a single column (narrow screens); see CardSlot.order. */
  order?: number;
}

/**
 * A card the page renders under this key. `order` is the position once the
 * page stacks into one column (below 1000px); without it the slot keeps its
 * place in reading order.
 */
export type CardSlot<K extends string> = K | { card: K; order?: number };

/** Slots side by side in equal widths (one column on narrow screens). */
export interface RowSlot<K extends string> {
  row: readonly (CardSlot<K> | PlannedSlot)[];
}

export type Slot<K extends string> = CardSlot<K> | PlannedSlot | RowSlot<K>;

/** A stack of slots `span` columns wide out of 12. Columns fill the grid left to right, wrapping like text. */
export interface Column<K extends string> {
  span: number;
  slots: readonly Slot<K>[];
}

export interface GridPage<K extends string> {
  columns: readonly Column<K>[];
}

/**
 * Place of a widget in the default dashboard: `x`, `y` on the 12-column grid, and `order` in the
 * stack narrower screens (8 and 4 columns) show, smallest first.
 */
export interface BoardPlace {
  x: number;
  y: number;
  order: number;
}

/**
 * Dashboard entry in grid units: `w` of 12 columns, `h` rows of GRID_ROW_HEIGHT. Entries with `at`
 * make up the default dashboard; the others only give the size a widget starts at when added.
 */
export type BoardSlot = { widget: string; w: number; h: number; at?: BoardPlace };

export interface BoardPage {
  slots: readonly BoardSlot[];
}

/**
 * Cards each page can place. The page module renders every key listed here
 * (TypeScript checks it); the layouts below decide where they go.
 */
export const PAGE_CARDS = {
  hackathons: ['filters', 'status', 'contests'],
  hackathonsProgress: ['status', 'entries', 'gatePass'],
  hackathonsAttention: ['status', 'items'],
  mail: ['folders', 'messages', 'reader'],
  serverStatus: ['summary', 'cpu', 'memory', 'gpu', 'disks', 'history', 'services', 'processes', 'backup', 'network', 'temperatures'],
  serverStatusVm: ['summary', 'cpu', 'memory', 'disk', 'container', 'history'],
  theme: ['presets', 'editor', 'preview'],
} as const satisfies Record<string, readonly string[]>;

export type GridPageId = keyof typeof PAGE_CARDS;
export type CardKey<P extends GridPageId> = (typeof PAGE_CARDS)[P][number];

/**
 * Default dashboard: the widgets with `at`, placed there; the rest of the registry is in the add
 * list at the size given here. Widget types are the keys in widgets/registry.ts. Each account and
 * device keeps its own arrangement once it is changed, so an edit here reaches only devices that
 * have not saved one.
 */
export const DASHBOARD_LAYOUT: BoardPage = {
  slots: [
    // Morning check first: the month calendar, then todos, meals and the timetable, then contests
    // over mail. Markets, server status, links and memo sit below all of them. Narrower screens
    // stack contests awaiting the owner first, then the calendar, todos, mail and meals.
    { widget: 'calendar-month', w: 4, h: 17, at: { x: 0, y: 0, order: 2 } },
    { widget: 'todos', w: 4, h: 6, at: { x: 4, y: 0, order: 3 } },
    { widget: 'meals', w: 4, h: 5, at: { x: 4, y: 6, order: 5 } },
    { widget: 'timetable', w: 4, h: 6, at: { x: 4, y: 11, order: 6 } },
    { widget: 'hackathons', w: 4, h: 9, at: { x: 8, y: 0, order: 1 } },
    { widget: 'mail', w: 4, h: 8, at: { x: 8, y: 9, order: 4 } },
    { widget: 'stocks', w: 4, h: 6, at: { x: 0, y: 17, order: 7 } },
    { widget: 'server-status', w: 4, h: 4, at: { x: 0, y: 23, order: 10 } },
    { widget: 'crypto', w: 4, h: 4, at: { x: 4, y: 17, order: 8 } },
    { widget: 'economy', w: 4, h: 4, at: { x: 4, y: 21, order: 9 } },
    { widget: 'memo', w: 4, h: 7, at: { x: 4, y: 25, order: 12 } },
    { widget: 'links', w: 4, h: 6, at: { x: 8, y: 17, order: 11 } },
    { widget: 'calendar', w: 4, h: 6 },
    { widget: 'quota', w: 4, h: 5 },
    // Starts empty (repositories are added in its edit form), so it is not on the default dashboard.
    { widget: 'github', w: 4, h: 8 },
    // Tabs of other widgets in one cell; tall enough for the tallest usual tab (mail, todos).
    { widget: 'group', w: 4, h: 8 },
    // A JSON API through the server and a template; room for a short list.
    { widget: 'custom-api', w: 4, h: 6 },
  ],
};

/** Pages built from cards on the 12-column page grid. */
export const GRID_PAGES: { readonly [P in GridPageId]: GridPage<CardKey<P>> } = {
  hackathons: {
    columns: [{ span: 12, slots: ['filters', 'status', 'contests'] }],
  },
  hackathonsProgress: {
    columns: [{ span: 12, slots: ['status', 'entries', 'gatePass'] }],
  },
  hackathonsAttention: {
    columns: [{ span: 12, slots: ['status', 'items'] }],
  },
  mail: {
    columns: [
      { span: 2, slots: ['folders'] },
      { span: 3, slots: ['messages'] },
      { span: 7, slots: ['reader'] },
    ],
  },
  serverStatus: {
    columns: [
      { span: 12, slots: ['summary', { row: ['cpu', 'memory', 'gpu', 'disks'] }, 'history'] },
      { span: 7, slots: ['services', 'processes'] },
      { span: 5, slots: ['backup', 'network', 'temperatures'] },
    ],
  },
  serverStatusVm: {
    columns: [
      { span: 12, slots: ['summary', { row: ['cpu', 'memory', 'disk'] }, 'container', 'history'] },
    ],
  },
  theme: {
    columns: [
      { span: 7, slots: ['presets', 'editor'] },
      { span: 5, slots: ['preview'] },
    ],
  },
};
