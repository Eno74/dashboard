import { useEffect, useMemo, useState } from 'react';
import { type LayoutItem, ResponsiveGridLayout, verticalCompactor } from 'react-grid-layout';
import { calcGridColWidth, calcGridItemWHPx } from 'react-grid-layout/core';
import {
  BREAKPOINTS,
  breakpointFor,
  COLLAPSED_ROWS,
  COLS,
  GRID_GAP,
  GRID_ROW_HEIGHT,
  gridWidthFor,
  isCollapsed,
} from '../lib/layout.ts';
import { useDashboardSurface, useWidgetEntrance } from '../space/portalTransition.ts';
import { useActiveAccount } from '../lib/session.ts';
import { useGridWidth } from './useGridWidth.ts';
import { findWidget, RETIRED_WIDGET_TYPES, widgetDefinitions } from '../widgets/registry.ts';
import { GROUP_TYPE, groupConfigOf } from '../widgets/group.ts';
import { JUMP_WIDGET_TYPES, usePendingJump } from '../lib/jump.ts';
import type { DashboardPage } from '../lib/model.ts';
import { PAGE_PANEL_ID, PageBar, tabId } from './PageBar.tsx';
import { SearchBox } from '../start/SearchBox.tsx';
import { useDashboardLayout } from './useDashboardLayout.ts';
import { AccountMenu } from './AccountMenu.tsx';
import { AccessPanel } from './AccessPanel.tsx';
import { useDragAutoScroll } from './useDragAutoScroll.ts';
import { WidgetFrame } from './WidgetFrame.tsx';
import { Toast } from '../widgets/SaveStatus.tsx';
import { ServerBanner } from '../layout/ServerBanner.tsx';
import { settings, updateSettings } from '../lib/cache.ts';
import { useStore } from '../lib/useCached.ts';
import { StatusBar } from './StatusBar.tsx';
import { LinksView } from './LinksView.tsx';
import { type DashboardView, viewOf, withView } from './viewMode.ts';

const MARGIN = [GRID_GAP, GRID_GAP] as const;
/** The page shell already pads the grid. */
const CONTAINER_PADDING = [0, 0] as const;
/** While editing, the whole head of a widget moves it; nested cards in a widget body do not. */
const GRID_DRAG_HANDLE = '.widget-frame.is-editing > .card-head';
/** Controls in the head keep working instead of starting a drag. */
const GRID_DRAG_CANCEL = 'button, a, input, select, textarea, label, [role="button"]';

/** Whether a page shows a widget of this type, on its own or as a tab of a group. */
function pageHolds(page: DashboardPage, type: string): boolean {
  return page.widgets.some((widget) => widget.type === type || (widget.type === GROUP_TYPE &&
    groupConfigOf(widget.config, RETIRED_WIDGET_TYPES).tabs.some((tab) => tab.type === type)));
}

// Dashboard view, opened from the start screen.
export function Dashboard() {
  const { session, account } = useActiveAccount();
  const dashboard = useDashboardLayout(account?.id ?? null);
  const [editing, setEditing] = useState(false);
  const { statusBar, linksOnlyPages } = useStore(settings);
  const { page: layout, pages } = dashboard;
  const tabbed = pages.length > 1 || editing;
  // Each page keeps its own view (widgets or links only).
  const view = viewOf(linksOnlyPages, layout.id);
  const setView = (next: DashboardView) => {
    setEditing(false);
    updateSettings({ linksOnlyPages: withView(linksOnlyPages, layout.id, next) });
  };
  // A search-palette jump to a todo or memo shows the first page whose widgets hold it when the shown
  // page has none, in the widget view (the links-only view holds neither).
  const jump = usePendingJump();
  // biome-ignore lint/correctness/useExhaustiveDependencies: only a new jump switches the page and view
  useEffect(() => {
    if (jump === null) return;
    const type = JUMP_WIDGET_TYPES[jump.kind];
    const target = pageHolds(layout, type) ? layout : (pages.find((candidate) => pageHolds(candidate, type)) ?? layout);
    if (target.id !== layout.id) dashboard.selectPage(target.id);
    if (viewOf(linksOnlyPages, target.id) === 'links') {
      setEditing(false);
      updateSettings({ linksOnlyPages: withView(linksOnlyPages, target.id, 'widgets') });
    }
  }, [jump]);
  const { width, containerRef, mounted } = useGridWidth();
  const autoScroll = useDragAutoScroll();
  const breakpoint = breakpointFor(width);
  // Columns stop growing at MAX_COL_WIDTH; the grid is centred in the rest of the container.
  const gridWidth = gridWidthFor(width);
  // While resizing, the grid item follows the pointer but the result snaps to
  // grid cells; the frame is drawn at the snapped size so it matches the outline.
  // It is pinned to the corner opposite the dragged handle, which stays put.
  const [resized, setResized] = useState<{
    i: string;
    w: number;
    h: number;
    fromTop: boolean;
    fromLeft: boolean;
  } | null>(null);
  const trackResize = (
    _layout: unknown,
    _old: unknown,
    item: LayoutItem | null,
    _placeholder: unknown,
    event: Event,
  ) => {
    if (item === null) {
      setResized(null);
      return;
    }
    const handle = event.target instanceof Element ? event.target.closest('.react-resizable-handle') : null;
    const axis = /react-resizable-handle-(\w+)/.exec(handle?.className ?? '')?.[1];
    setResized((current) => ({
      i: item.i,
      w: item.w,
      h: item.h,
      // Later resize events can target the page, not the handle; keep the start's axis.
      fromTop: axis === undefined ? (current?.fromTop ?? false) : axis.includes('n'),
      fromLeft: axis === undefined ? (current?.fromLeft ?? false) : axis.includes('w'),
    }));
  };
  const colWidth = calcGridColWidth({
    margin: MARGIN,
    containerPadding: CONTAINER_PADDING,
    containerWidth: gridWidth,
    cols: COLS[breakpoint],
    rowHeight: GRID_ROW_HEIGHT,
    maxRows: Number.POSITIVE_INFINITY,
  });
  useWidgetEntrance(containerRef, mounted);
  useDashboardSurface(containerRef, mounted);

  // Minimum sizes come from the registry; unknown widget types have none. A saved
  // size below the minimum (older layouts, narrower breakpoints) is enlarged so
  // the widget content keeps room; the compactor then resolves the overlaps. A collapsed
  // widget is drawn at its head's height without resize handles, and the ones below move up.
  const gridLayouts = useMemo(() => {
    const typeById = new Map(layout.widgets.map((widget) => [widget.id, widget.type] as const));
    const collapsed = new Set(layout.widgets.filter(isCollapsed).map((widget) => widget.id));
    const result: Record<string, LayoutItem[]> = {};
    for (const [name, items] of Object.entries(layout.layouts)) {
      const cols: number = name in COLS ? COLS[name as keyof typeof COLS] : Number.POSITIVE_INFINITY;
      const sized = items.map((item) => {
        const type = typeById.get(item.i);
        const min = type === undefined ? undefined : findWidget(type)?.minSize;
        let fitted: LayoutItem = item;
        if (min !== undefined) {
          const w = Math.min(Math.max(item.w, min.w), cols);
          fitted = { ...item, w, x: Math.min(item.x, cols - w), h: Math.max(item.h, min.h), minW: Math.min(min.w, cols), minH: min.h };
        }
        return collapsed.has(item.i)
          ? { ...fitted, h: COLLAPSED_ROWS, minH: COLLAPSED_ROWS, isResizable: false }
          : fitted;
      });
      result[name] = Number.isFinite(cols) ? [...verticalCompactor.compact(sized, cols)] : sized;
    }
    return result;
  }, [layout]);

  // The grid container stays mounted so its width is measured before the grid first paints.

  return (
    <main className="page dashboard">
      {account !== null && (
        <div className="dashboard-tools">
          <button
            type="button"
            className="dashboard-edit"
            aria-pressed={view === 'links'}
            aria-label="링크만 보기"
            title={view === 'links' ? '위젯 보기로 돌아가기' : '링크만 보기'}
            onClick={() => setView(view === 'links' ? 'widgets' : 'links')}
          >
            <svg
              viewBox="0 0 24 24"
              width="20"
              height="20"
              aria-hidden="true"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              {view === 'links' ? (
                <path d="M4 4h7v7H4zM13 4h7v7h-7zM4 13h7v7H4zM13 13h7v7h-7z" />
              ) : (
                <path d="M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1" />
              )}
            </svg>
          </button>
          {view === 'widgets' && (
          <button
            type="button"
            className="dashboard-edit"
            aria-pressed={editing}
            aria-label={editing ? '편집 끝내기' : '배치 편집'}
            title={editing ? '편집 끝내기' : '배치 편집'}
            onClick={() => setEditing((now) => !now)}
          >
            <svg
              viewBox="0 0 24 24"
              width="20"
              height="20"
              aria-hidden="true"
              fill="none"
              stroke="currentColor"
              strokeWidth="2"
              strokeLinecap="round"
              strokeLinejoin="round"
            >
              {editing ? <path d="M5 12.5l4.5 4.5L19 7.5" /> : <path d="M4 20h4L19 9l-4-4L4 16v4zM13.5 6.5l4 4" />}
            </svg>
          </button>
          )}
          {editing && (
            <div className="dashboard-add-pill">
              <select
                aria-label="추가할 위젯 종류"
                value=""
                onChange={(event) => {
                  const definition = findWidget(event.target.value);
                  if (definition !== undefined) {
                    dashboard.add(definition);
                    setEditing(false);
                  }
                }}
              >
                <option value="" disabled>위젯 추가</option>
                {widgetDefinitions.map((definition) => (
                  <option key={definition.type} value={definition.type}>
                    {definition.title}
                  </option>
                ))}
              </select>
            </div>
          )}
        </div>
      )}
      {account !== null && (
        <header className="dashboard-bar">
          {statusBar && <StatusBar />}
          {editing && (
            <label className="pill status-bar-toggle">
              <input type="checkbox" checked={statusBar} onChange={(event) => updateSettings({ statusBar: event.target.checked })} />
              상단 막대
            </label>
          )}
          <AccountMenu key={account.id} account={account} />
        </header>
      )}
      <div className="dashboard-search">
        <SearchBox />
      </div>
      {account !== null && <ServerBanner />}
      {account !== null && (
        <PageBar
          pages={pages}
          active={layout.id}
          editing={editing}
          onSelect={dashboard.selectPage}
          onAdd={dashboard.addPage}
          onRename={dashboard.renamePage}
          onMove={dashboard.movePage}
          onRemove={(id) => {
            dashboard.removePage(id);
            if (linksOnlyPages.includes(id)) updateSettings({ linksOnlyPages: withView(linksOnlyPages, id, 'widgets') });
          }}
        />
      )}
      {account !== null && dashboard.unsaved && (
        <Toast alert>이 브라우저에 배치를 저장하지 못했습니다. 이 탭을 닫으면 방금 바꾼 배치가 사라집니다.</Toast>
      )}
      <div
        ref={containerRef}
        className={editing ? 'dashboard-grid is-editing' : 'dashboard-grid'}
        {...(account !== null && tabbed ? { id: PAGE_PANEL_ID, role: 'tabpanel', 'aria-labelledby': tabId(layout.id) } : {})}
      >
        {account === null ? <AccessPanel session={session} /> : view === 'links' ? <LinksView /> : mounted && (
          <ResponsiveGridLayout
            key={`${account.id}:${layout.id}`}
            width={gridWidth}
            style={{ width: gridWidth, marginInline: 'auto' }}
            breakpoint={breakpoint}
            breakpoints={BREAKPOINTS}
            cols={COLS}
            layouts={gridLayouts}
            rowHeight={GRID_ROW_HEIGHT}
            margin={MARGIN}
            containerPadding={CONTAINER_PADDING}
            dragConfig={{ enabled: editing, handle: GRID_DRAG_HANDLE, cancel: GRID_DRAG_CANCEL }}
            resizeConfig={{ enabled: editing, handles: ['nw', 'ne', 'sw', 'se', 's', 'e', 'w'] }}
            onDragStart={autoScroll.start}
            onDragStop={(items) => {
              autoScroll.stop();
              dashboard.setPositions(breakpoint, items);
            }}
            onResizeStart={(items, old, item, placeholder, event) => {
              autoScroll.start();
              trackResize(items, old, item, placeholder, event);
            }}
            onResize={trackResize}
            onResizeStop={(items) => {
              autoScroll.stop();
              setResized(null);
              dashboard.setPositions(breakpoint, items);
            }}
          >
            {layout.widgets.map((widget) => (
              <div key={widget.id} className="widget">
                <WidgetFrame
                  widget={widget}
                  editing={editing}
                  size={
                    resized?.i === widget.id
                      ? {
                          width: calcGridItemWHPx(resized.w, colWidth, MARGIN[0]),
                          height: calcGridItemWHPx(resized.h, GRID_ROW_HEIGHT, MARGIN[1]),
                          position: 'absolute',
                          ...(resized.fromTop ? { bottom: 0 } : { top: 0 }),
                          ...(resized.fromLeft ? { right: 0 } : { left: 0 }),
                        }
                      : undefined
                  }
                  onRemove={() => dashboard.remove(widget.id)}
                  moveTargets={pages.filter((page) => page.id !== layout.id)}
                  onMove={(pageId) => dashboard.moveWidget(widget.id, pageId)}
                  onConfigChange={(config) => dashboard.setConfig(widget.id, config)}
                />
              </div>
            ))}
          </ResponsiveGridLayout>
        )}
      </div>
    </main>
  );
}
