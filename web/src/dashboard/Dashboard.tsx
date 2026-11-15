import { type CSSProperties, useMemo, useState } from 'react';
import { type LayoutItem, ResponsiveGridLayout, useContainerWidth, verticalCompactor } from 'react-grid-layout';
import { calcGridColWidth, calcGridItemWHPx } from 'react-grid-layout/core';
import { BREAKPOINTS, breakpointFor, COLS } from '../lib/layout.ts';
import type { WidgetInstance } from '../lib/model.ts';
import { useWidgetEntrance } from '../lib/portalTransition.ts';
import { CacheStatus } from '../widgets/CacheStatus.tsx';
import { findWidget, widgetDefinitions } from '../widgets/registry.ts';
import { SaveMessage, Toast } from '../widgets/SaveStatus.tsx';
import { WidgetBoundary } from '../widgets/WidgetBoundary.tsx';
import { SearchBox } from '../start/SearchBox.tsx';
import { type LayoutSaveState, useDashboardLayout } from './useDashboardLayout.ts';

const ROW_HEIGHT = 48;
const MARGIN = [12, 12] as const;

// Dashboard view, opened from the start screen.
export function Dashboard() {
  const dashboard = useDashboardLayout();
  const [editing, setEditing] = useState(false);
  const [toAdd, setToAdd] = useState(widgetDefinitions[0]?.type ?? '');
  const { width, containerRef, mounted } = useContainerWidth();
  const breakpoint = breakpointFor(width);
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
    containerPadding: MARGIN,
    containerWidth: width,
    cols: COLS[breakpoint],
    rowHeight: ROW_HEIGHT,
    maxRows: Number.POSITIVE_INFINITY,
  });
  const { cached, layout } = dashboard;
  useWidgetEntrance(containerRef, mounted);

  // Minimum sizes come from the registry; unknown widget types have none. A saved
  // size below the minimum (older layouts, narrower breakpoints) is enlarged so
  // the widget content keeps room; the compactor then resolves the overlaps.
  const gridLayouts = useMemo(() => {
    const typeById = new Map(layout.widgets.map((widget) => [widget.id, widget.type] as const));
    const result: Record<string, LayoutItem[]> = {};
    for (const [name, items] of Object.entries(layout.layouts)) {
      const cols: number = name in COLS ? COLS[name as keyof typeof COLS] : Number.POSITIVE_INFINITY;
      const sized = items.map((item) => {
        const type = typeById.get(item.i);
        const min = type === undefined ? undefined : findWidget(type)?.minSize;
        if (min === undefined) return item;
        const w = Math.min(Math.max(item.w, min.w), cols);
        return {
          ...item,
          w,
          x: Math.min(item.x, cols - w),
          h: Math.max(item.h, min.h),
          minW: Math.min(min.w, cols),
          minH: min.h,
        };
      });
      result[name] = Number.isFinite(cols) ? [...verticalCompactor.compact(sized, cols)] : sized;
    }
    return result;
  }, [layout]);

  // The grid container stays mounted so its width is measured from the first render.
  const definitionToAdd = findWidget(toAdd);

  return (
    <main className="dashboard">
      <header className="dashboard-bar">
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
        {editing && (
          <form
            className="dashboard-add-pill"
            onSubmit={(event) => {
              event.preventDefault();
              if (definitionToAdd !== undefined) dashboard.add(definitionToAdd);
            }}
          >
            <button type="submit">위젯 추가</button>
            <select aria-label="추가할 위젯 종류" value={toAdd} onChange={(event) => setToAdd(event.target.value)}>
              {widgetDefinitions.map((definition) => (
                <option key={definition.type} value={definition.type}>
                  {definition.title}
                </option>
              ))}
            </select>
          </form>
        )}
      </header>
      {editing && (
        <p className="dashboard-hint">
          제목 줄을 끌어 옮기고 오른쪽 아래 모서리로 크기를 바꿉니다. 삭제는 배치와 위젯 설정만 지웁니다.
        </p>
      )}
      <div className="dashboard-search">
        <SearchBox />
      </div>
      <LayoutStatus state={dashboard.state} onRetry={() => void dashboard.retry()} />
      <CacheStatus cached={cached} label="배치" />
      {cached.data === null && cached.error === null && (
        <p>서버에 저장된 배치가 없어 기본 배치를 보여줍니다. 배치를 편집하면 서버에 저장합니다.</p>
      )}
      <div ref={containerRef}>
        {mounted && (
          <ResponsiveGridLayout
            width={width}
            breakpoint={breakpoint}
            breakpoints={BREAKPOINTS}
            cols={COLS}
            layouts={gridLayouts}
            rowHeight={ROW_HEIGHT}
            margin={MARGIN}
            dragConfig={{ enabled: editing, handle: '.widget-handle' }}
            resizeConfig={{ enabled: editing, handles: ['nw', 'ne', 'sw', 'se'] }}
            onDragStop={(items) => dashboard.setPositions(breakpoint, items)}
            onResizeStart={trackResize}
            onResize={trackResize}
            onResizeStop={(items) => {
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
                          height: calcGridItemWHPx(resized.h, ROW_HEIGHT, MARGIN[1]),
                          position: 'absolute',
                          ...(resized.fromTop ? { bottom: 0 } : { top: 0 }),
                          ...(resized.fromLeft ? { right: 0 } : { left: 0 }),
                        }
                      : undefined
                  }
                  onRemove={() => dashboard.remove(widget.id)}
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

function LayoutStatus({ state, onRetry }: { state: LayoutSaveState; onRetry: () => void }) {
  switch (state.kind) {
    case 'pending':
      return <Toast>배치 변경을 저장하는 중입니다…</Toast>;
    case 'failed':
      return (
        <Toast alert>
          배치를 서버에 저장하지 못했습니다. 이 화면의 배치는 저장되지 않았습니다. {state.message}{' '}
          <button type="button" onClick={onRetry}>
            다시 저장
          </button>
        </Toast>
      );
    default:
      return <SaveMessage state={state} />;
  }
}

interface FrameProps {
  widget: WidgetInstance;
  editing: boolean;
  /** Pixel size to draw at instead of filling the grid item (during a resize). */
  size: CSSProperties | undefined;
  onRemove: () => void;
  onConfigChange: (config: Record<string, unknown>) => void;
}

function WidgetFrame({ widget, editing, size, onRemove, onConfigChange }: FrameProps) {
  const definition = findWidget(widget.type);
  const Content = definition?.component;
  const title = definition?.title ?? widget.type;
  const [headerActionsTarget, setHeaderActionsTarget] = useState<HTMLDivElement | null>(null);

  return (
    <article className="widget-frame" data-type={widget.type} style={size} aria-label={title}>
      <header className="widget-head">
        <h2 className={editing ? 'widget-handle' : undefined}>{title}</h2>
        <div className="widget-header-actions" ref={setHeaderActionsTarget} />
        {editing && (
          <button type="button" onClick={onRemove}>
            삭제
          </button>
        )}
      </header>
      <div className="widget-body">
        {Content === undefined ? (
          <p role="status">
            지원되지 않는 위젯 종류(‘{widget.type}’)입니다. 저장된 배치에는 그대로 남아 있으며, 삭제할 수 있습니다.
          </p>
        ) : (
          <WidgetBoundary title={title}>
            <Content instance={widget} onConfigChange={onConfigChange} headerActionsTarget={headerActionsTarget} />
          </WidgetBoundary>
        )}
      </div>
    </article>
  );
}
