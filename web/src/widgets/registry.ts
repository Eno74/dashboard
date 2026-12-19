// Widget registry. A new widget that only reads existing caches is one file in
// widgets/, one entry here and its place in lib/layoutConfig.ts; docs/architecture.md
// section 7 lists the rest (a new data source, server resource) for widgets that need them.
import type { ComponentType } from 'react';
import { normalizeLayout, type Placement, placedLayouts, type Size } from '../lib/layout.ts';
import { DASHBOARD_LAYOUT } from '../lib/layoutConfig.ts';
import type { DashboardLayout, WidgetInstance } from '../lib/model.ts';
import { CalendarMonthWidget } from './CalendarMonthWidget.tsx';
import { CalendarWidget } from './CalendarWidget.tsx';
import { CryptoWidget } from './CryptoWidget.tsx';
import { CustomApiWidget } from './CustomApiWidget.tsx';
import { EconomyWidget } from './EconomyWidget.tsx';
import { GithubWidget } from './GithubWidget.tsx';
import { GROUP_TYPE } from './group.ts';
import { GroupWidget } from './GroupWidget.tsx';
import { HackathonsWidget } from './HackathonsWidget.tsx';
import { LinksWidget } from './LinksWidget.tsx';
import { MailWidget } from './MailWidget.tsx';
import { MealWidget } from './MealWidget.tsx';
import { MemoWidget } from './MemoWidget.tsx';
import { ServerStatusWidget } from './ServerStatusWidget.tsx';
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
  /** Smallest grid size the content fits; the default size and place are in lib/layoutConfig.ts. */
  minSize: Size;
}

export const widgetDefinitions: readonly WidgetDefinition[] = [
  { type: 'links', title: '링크', component: LinksWidget, minSize: { w: 2, h: 3 } },
  { type: 'memo', title: '메모', component: MemoWidget, minSize: { w: 3, h: 4 } },
  { type: 'timetable', title: '시간표', component: TimetableWidget, minSize: { w: 4, h: 6 } },
  { type: 'calendar', title: '일정', component: CalendarWidget, minSize: { w: 3, h: 4 } },
  { type: 'calendar-month', title: '달력', component: CalendarMonthWidget, minSize: { w: 4, h: 6 } },
  { type: 'meals', title: '식단', component: MealWidget, minSize: { w: 3, h: 4 } },
  { type: 'todos', title: '할 일', component: TodoWidget, minSize: { w: 3, h: 4 } },
  { type: 'stocks', title: '주식', component: StocksWidget, minSize: { w: 3, h: 4 } },
  { type: 'crypto', title: '코인', component: CryptoWidget, minSize: { w: 3, h: 3 } },
  { type: 'economy', title: '경제 지표', component: EconomyWidget, minSize: { w: 3, h: 3 } },
  { type: 'github', title: 'GitHub', component: GithubWidget, minSize: { w: 3, h: 4 } },
  { type: 'hackathons', title: '공모전', component: HackathonsWidget, minSize: { w: 3, h: 3 } },
  { type: 'mail', title: '메일', component: MailWidget, minSize: { w: 3, h: 3 } },
  { type: 'server-status', title: '서버 상태', component: ServerStatusWidget, minSize: { w: 3, h: 4 } },
  { type: GROUP_TYPE, title: '탭 묶음', component: GroupWidget, minSize: { w: 3, h: 4 } },
  { type: 'custom-api', title: '사용자 API', component: CustomApiWidget, minSize: { w: 3, h: 3 } },
];

/** Removed widget kinds. Saved instances are dropped instead of shown as unsupported. */
export const RETIRED_WIDGET_TYPES: Readonly<Record<string, true>> = { school: true };

const FALLBACK_SIZE: Size = { w: 4, h: 4 };

export function findWidget(type: string): WidgetDefinition | undefined {
  return widgetDefinitions.find((definition) => definition.type === type);
}

/**
 * Grid size a widget starts at: its dashboard entry in layoutConfig.ts. Types
 * without one (unknown or not placed by default) keep a neutral size so their
 * saved position stays usable.
 */
export function sizeOf(widget: WidgetInstance): Size {
  const slot = DASHBOARD_LAYOUT.slots.find((entry) => entry.widget === widget.type);
  return slot === undefined ? FALLBACK_SIZE : { w: slot.w, h: slot.h };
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

/**
 * Layout used until one was saved: the registered widgets DASHBOARD_LAYOUT places (`at`), at their
 * place on the widest grid and stacked in their `order` on narrower ones.
 */
export function defaultLayout(): DashboardLayout {
  const widgets: WidgetInstance[] = [];
  const placements: Placement[] = [];
  for (const slot of DASHBOARD_LAYOUT.slots) {
    const definition = findWidget(slot.widget);
    if (definition === undefined || slot.at === undefined) continue;
    const instance = createInstance(definition);
    widgets.push(instance);
    placements.push({ i: instance.id, x: slot.at.x, y: slot.at.y, w: slot.w, h: slot.h, order: slot.at.order });
  }
  return normalizeLayout({ version: 1, widgets, layouts: placedLayouts(placements) }, sizeOf);
}
