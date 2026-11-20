// Widget registry. A new widget that only reads existing caches is one file in
// widgets/ plus one entry here; docs/architecture.md section 7 lists the rest
// (a new data source, server resource) for widgets that need them.
import type { ComponentType } from 'react';
import { addWidget, emptyLayout, type Size } from '../lib/layout.ts';
import type { DashboardLayout, WidgetInstance } from '../lib/model.ts';
import { CalendarMonthWidget } from './CalendarMonthWidget.tsx';
import { CalendarWidget } from './CalendarWidget.tsx';
import { CryptoWidget } from './CryptoWidget.tsx';
import { EconomyWidget } from './EconomyWidget.tsx';
import { HackathonsWidget } from './HackathonsWidget.tsx';
import { LinksWidget } from './LinksWidget.tsx';
import { MailWidget } from './MailWidget.tsx';
import { MealWidget } from './MealWidget.tsx';
import { MemoWidget } from './MemoWidget.tsx';
import { StocksWidget } from './StocksWidget.tsx';
import { TimetableWidget } from './TimetableWidget.tsx';
import { TodoWidget } from './TodoWidget.tsx';
import type { WidgetProps } from './types.ts';

export interface WidgetDefinition {
  /** Stored in WidgetInstance.type; never rename a released key. */
  type: string;
  /** Name shown in the widget header and the add list. */
  title: string;
  component: ComponentType<WidgetProps>;
  /** Grid units on the widest breakpoint (12 columns); narrower ones are clamped to their columns. */
  defaultSize: Size;
  minSize: Size;
}

export const widgetDefinitions: readonly WidgetDefinition[] = [
  { type: 'links', title: '링크', component: LinksWidget, defaultSize: { w: 4, h: 5 }, minSize: { w: 2, h: 3 } },
  { type: 'memo', title: '메모', component: MemoWidget, defaultSize: { w: 4, h: 8 }, minSize: { w: 3, h: 4 } },
  {
    type: 'timetable',
    title: '시간표',
    component: TimetableWidget,
    defaultSize: { w: 8, h: 12 },
    minSize: { w: 4, h: 6 },
  },
  { type: 'calendar', title: '일정', component: CalendarWidget, defaultSize: { w: 4, h: 6 }, minSize: { w: 3, h: 4 } },
  {
    type: 'calendar-month',
    title: '달력',
    component: CalendarMonthWidget,
    defaultSize: { w: 5, h: 8 },
    minSize: { w: 4, h: 6 },
  },
  { type: 'meals', title: '식단', component: MealWidget, defaultSize: { w: 4, h: 7 }, minSize: { w: 3, h: 4 } },
  { type: 'todos', title: '할 일', component: TodoWidget, defaultSize: { w: 4, h: 6 }, minSize: { w: 3, h: 4 } },
  { type: 'stocks', title: '주식', component: StocksWidget, defaultSize: { w: 4, h: 7 }, minSize: { w: 3, h: 4 } },
  { type: 'crypto', title: '코인', component: CryptoWidget, defaultSize: { w: 4, h: 5 }, minSize: { w: 3, h: 3 } },
  { type: 'economy', title: '경제 지표', component: EconomyWidget, defaultSize: { w: 4, h: 5 }, minSize: { w: 3, h: 3 } },
  { type: 'hackathons', title: '공모전', component: HackathonsWidget, defaultSize: { w: 4, h: 5 }, minSize: { w: 3, h: 3 } },
  { type: 'mail', title: '메일', component: MailWidget, defaultSize: { w: 4, h: 5 }, minSize: { w: 3, h: 3 } },
];

/** Removed widget kinds. Saved instances are dropped instead of shown as unsupported. */
export const RETIRED_WIDGET_TYPES: Readonly<Record<string, true>> = { school: true };

const FALLBACK_SIZE: Size = { w: 4, h: 4 };

export function findWidget(type: string): WidgetDefinition | undefined {
  return widgetDefinitions.find((definition) => definition.type === type);
}

/** Grid size of a widget; unknown types keep a neutral size so their saved position stays usable. */
export function sizeOf(widget: WidgetInstance): Size {
  return findWidget(widget.type)?.defaultSize ?? FALLBACK_SIZE;
}

/** A random UUID v4. crypto.randomUUID needs a secure context, and this page may be served over plain http. */
function newId(): string {
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = ((bytes[6] ?? 0) & 0x0f) | 0x40;
  bytes[8] = ((bytes[8] ?? 0) & 0x3f) | 0x80;
  const hex = Array.from(bytes, (byte) => byte.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function createInstance(definition: WidgetDefinition): WidgetInstance {
  return { id: newId(), type: definition.type, config: {} };
}

/** Layout used until one was saved: one widget of every registered type. */
export function defaultLayout(): DashboardLayout {
  return widgetDefinitions.reduce(
    (layout, definition) => addWidget(layout, createInstance(definition), sizeOf),
    emptyLayout(),
  );
}
