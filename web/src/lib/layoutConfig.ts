// Where every card sits: which cards each page shows, in what order and size.
// Moving, resizing, removing a card or adding a planned placeholder is an edit
// to this file only. README '배치와 위젯 자리' explains each step, and #/layout
// previews every page from this file.
import { DASHBOARD_HASH, HACKATHONS_HASH, hackathonsHash, MAIL_HASH, STOCKS_HASH, stocksHash } from './route.ts';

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
  title: string;
  /** Hash of the screen that shows this layout. */
  hash: string;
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
export type BoardSlot = ({ widget: string } | PlannedSlot) & { w: number; h: number; at?: BoardPlace };

export interface BoardPage {
  title: string;
  hash: string;
  slots: readonly BoardSlot[];
}

/**
 * Cards each page can place. The page module renders every key listed here
 * (TypeScript checks it); the layouts below decide where they go.
 */
export const PAGE_CARDS = {
  stocksHome: ['weather', 'indices', 'ranking', 'returns', 'backtest', 'economy', 'upcoming', 'news', 'sentiment'],
  stocksDetail: ['weather', 'quote', 'chart', 'disclosures', 'flow', 'reports', 'grade', 'range', 'events', 'news'],
  stocksSchedule: ['schedule'],
  hackathons: ['filters', 'status', 'contests'],
  hackathonsRunner: ['status', 'runs'],
  hackathonsBriefs: ['summary', 'briefs'],
  mail: ['folders', 'messages', 'reader'],
} as const satisfies Record<string, readonly string[]>;

export type GridPageId = keyof typeof PAGE_CARDS;
export type CardKey<P extends GridPageId> = (typeof PAGE_CARDS)[P][number];

/**
 * Default dashboard: the widgets with `at`, placed there; the rest of the registry is in the add
 * list at the size given here. Widget types are the keys in widgets/registry.ts. Each account and
 * device keeps its own arrangement once it is changed, so an edit here reaches only devices that
 * have not saved one. Planned slots show only on #/layout: the live dashboard holds what the user
 * placed.
 */
export const DASHBOARD_LAYOUT: BoardPage = {
  title: '대시보드',
  hash: DASHBOARD_HASH,
  slots: [
    // Three columns: links over todos, the month calendar the height of both, mail over stocks.
    { widget: 'links', w: 4, h: 6, at: { x: 0, y: 0, order: 3 } },
    { widget: 'todos', w: 4, h: 7, at: { x: 0, y: 6, order: 2 } },
    { widget: 'calendar-month', w: 4, h: 13, at: { x: 4, y: 0, order: 1 } },
    { widget: 'mail', w: 4, h: 7, at: { x: 8, y: 0, order: 4 } },
    { widget: 'stocks', w: 4, h: 6, at: { x: 8, y: 7, order: 5 } },
    { widget: 'memo', w: 4, h: 8 },
    { widget: 'timetable', w: 8, h: 12 },
    { widget: 'calendar', w: 4, h: 6 },
    { widget: 'meals', w: 4, h: 7 },
    { widget: 'crypto', w: 4, h: 5 },
    { widget: 'economy', w: 4, h: 5 },
    { widget: 'hackathons', w: 4, h: 5 },
  ],
};

/** Pages built from cards on the 12-column page grid, in the order #/layout shows them. */
export const GRID_PAGES: { readonly [P in GridPageId]: GridPage<CardKey<P>> } = {
  stocksHome: {
    title: '주식 · 홈',
    hash: STOCKS_HASH,
    columns: [
      { span: 12, slots: ['weather', 'indices'] },
      {
        span: 9,
        slots: [
          'ranking',
          'returns',
          'backtest',
        ],
      },
      {
        span: 3,
        slots: [
          'economy',
          'upcoming',
          'news',
          'sentiment',
        ],
      },
    ],
  },
  stocksDetail: {
    title: '주식 · 종목',
    hash: stocksHash('stock'),
    columns: [
      { span: 12, slots: [{ card: 'weather', order: 2 }] },
      {
        span: 9,
        slots: [
          { card: 'quote', order: 1 },
          { card: 'chart', order: 3 },
          // Under the chart it marks; last on one column, after the news.
          { card: 'disclosures', order: 10 },
          {
            row: [
              { card: 'flow', order: 6 },
              { card: 'reports', order: 7 },
            ],
          },
          { card: 'news', order: 9 },
        ],
      },
      {
        span: 3,
        slots: [
          { card: 'grade', order: 4 },
          { card: 'range', order: 5 },
          { card: 'events', order: 8 },
        ],
      },
    ],
  },
  stocksSchedule: { title: '주식 · 일정', hash: stocksHash('schedule'), columns: [{ span: 12, slots: ['schedule'] }] },
  hackathons: {
    title: '공모전 · 신청',
    hash: HACKATHONS_HASH,
    columns: [{ span: 12, slots: ['filters', 'status', 'contests'] }],
  },
  hackathonsRunner: {
    title: '공모전 · 러너',
    hash: hackathonsHash('runner'),
    columns: [
      { span: 5, slots: ['status'] },
      { span: 7, slots: ['runs'] },
    ],
  },
  hackathonsBriefs: {
    title: '공모전 · 현황',
    hash: hackathonsHash('briefs'),
    columns: [{ span: 12, slots: ['summary', 'briefs'] }],
  },
  mail: {
    title: '메일',
    hash: MAIL_HASH,
    columns: [
      { span: 2, slots: ['folders'] },
      { span: 3, slots: ['messages'] },
      { span: 7, slots: ['reader'] },
    ],
  },
};
