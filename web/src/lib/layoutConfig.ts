// Where every card sits: which cards each page shows, in what order and size.
// Moving, resizing, removing a card or adding a planned placeholder is an edit
// to this file only. README '배치와 위젯 자리' explains each step, and #/layout
// previews every page from this file.
import { DASHBOARD_HASH, HACKATHONS_HASH, MAIL_HASH, STOCKS_HASH } from './route.ts';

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

/** Dashboard entry in grid units: `w` of 12 columns, `h` rows of GRID_ROW_HEIGHT. */
export type BoardSlot = ({ widget: string } | PlannedSlot) & { w: number; h: number };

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
  stocksHome: ['weather', 'indices', 'holdings', 'ranking', 'economy', 'upcoming'],
  stocksDetail: ['weather', 'quote', 'chart', 'reports', 'range', 'events', 'mine'],
  stocksHoldings: ['holdings'],
  stocksTrades: ['trades'],
  stocksSchedule: ['schedule'],
  hackathons: ['filters', 'status', 'contests'],
  mail: ['folders', 'messages', 'reader'],
} as const satisfies Record<string, readonly string[]>;

export type GridPageId = keyof typeof PAGE_CARDS;
export type CardKey<P extends GridPageId> = (typeof PAGE_CARDS)[P][number];

/**
 * Default dashboard: widgets in reading order with their size. Widget types are
 * the keys in widgets/registry.ts. Each account and device keeps its own
 * arrangement once it is changed, so an edit here reaches devices that have not
 * saved one. Planned slots show only on #/layout: the live dashboard holds what
 * the user placed.
 */
export const DASHBOARD_LAYOUT: BoardPage = {
  title: '대시보드',
  hash: DASHBOARD_HASH,
  slots: [
    { widget: 'links', w: 4, h: 5 },
    { widget: 'memo', w: 4, h: 8 },
    { widget: 'timetable', w: 8, h: 12 },
    { widget: 'calendar', w: 4, h: 6 },
    { widget: 'calendar-month', w: 5, h: 8 },
    { widget: 'meals', w: 4, h: 7 },
    { widget: 'todos', w: 4, h: 6 },
    { widget: 'stocks', w: 4, h: 7 },
    { widget: 'crypto', w: 4, h: 5 },
    { widget: 'economy', w: 4, h: 5 },
    { widget: 'hackathons', w: 4, h: 5 },
    { widget: 'mail', w: 4, h: 5 },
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
          'holdings',
          'ranking',
          { planned: '등급 백테스트', note: '등급 순서대로 1~3개월 성과가 나오는지 워크포워드 검증, 그냥 보유와 비교', issue: 15 },
        ],
      },
      {
        span: 3,
        slots: [
          'economy',
          'upcoming',
          { planned: '내 규칙 감시', note: '손절선·비중 한도·매수 금지 규칙의 상태와 알림', issue: 17 },
          { planned: '내 종목 뉴스', note: '보유·관심 종목 뉴스 헤드라인', issue: 22 },
          { planned: '보조 심리 지표', note: '풋/콜 비율·내재변동성·네이버 데이터랩·반도체 현물가', issue: 24 },
        ],
      },
    ],
  },
  stocksDetail: {
    title: '주식 · 종목',
    hash: STOCKS_HASH,
    columns: [
      { span: 12, slots: [{ card: 'weather', order: 2 }] },
      {
        span: 9,
        slots: [
          { card: 'quote', order: 1 },
          { card: 'chart', order: 3 },
          {
            row: [
              { planned: '수급', note: '외국인·기관·개인 순매수, 공매도, 대차잔고', issue: 18, order: 6 },
              { card: 'reports', order: 7 },
            ],
          },
          { planned: '뉴스', note: '이 종목의 뉴스 헤드라인', issue: 22, order: 10 },
        ],
      },
      {
        span: 3,
        slots: [
          { planned: '종합 등급', note: '7단계 등급(+3~−3), 좋게 보는 이유·걸리는 이유, 최근 6개월 등급', issue: 14, order: 4 },
          { card: 'range', order: 5 },
          { card: 'events', order: 8 },
          { card: 'mine', order: 9 },
        ],
      },
    ],
  },
  stocksHoldings: { title: '주식 · 보유', hash: STOCKS_HASH, columns: [{ span: 12, slots: ['holdings'] }] },
  stocksTrades: { title: '주식 · 매매 기록', hash: STOCKS_HASH, columns: [{ span: 12, slots: ['trades'] }] },
  stocksSchedule: { title: '주식 · 일정', hash: STOCKS_HASH, columns: [{ span: 12, slots: ['schedule'] }] },
  hackathons: {
    title: '공모전',
    hash: HACKATHONS_HASH,
    columns: [{ span: 12, slots: ['filters', 'status', 'contests'] }],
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
