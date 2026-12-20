import { type CSSProperties, type MouseEvent, useEffect, useState } from 'react';
import { JUMP_WIDGET_TYPES, usePendingJump } from '../lib/jump.ts';
import { isCollapsed, setCollapsed } from '../lib/layout.ts';
import type { DashboardPage, WidgetInstance } from '../lib/model.ts';
import { Card } from '../widgets/Card.tsx';
import { GROUP_TYPE, groupConfigOf } from '../widgets/group.ts';
import { findWidget, RETIRED_WIDGET_TYPES } from '../widgets/registry.ts';
import { WidgetBoundary } from '../widgets/WidgetBoundary.tsx';

interface Props {
  widget: WidgetInstance;
  editing: boolean;
  /** Pixel size to draw at instead of filling the grid item (during a resize). */
  size?: CSSProperties;
  onRemove?: () => void;
  /** Other pages the widget can move to while editing. */
  moveTargets?: readonly Pick<DashboardPage, 'id' | 'name'>[];
  onMove?: (pageId: string) => void;
  onConfigChange: (config: Record<string, unknown>) => void;
}

/** Controls in the head that keep their own click instead of folding the widget. */
const HEAD_CONTROLS = 'button, a, input, select, textarea, label, [role="button"]';

/**
 * One dashboard grid item: the card shell around a registered widget. The head folds the widget
 * (its button, or a click on the head outside layout editing); a folded widget renders no body.
 */
export function WidgetFrame({ widget, editing, size, onRemove, moveTargets = [], onMove, onConfigChange }: Props) {
  const definition = findWidget(widget.type);
  const Content = definition?.component;
  const title = definition?.title ?? widget.type;
  const [headerActionsTarget, setHeaderActionsTarget] = useState<HTMLDivElement | null>(null);
  const collapsed = isCollapsed(widget);
  const toggle = () => onConfigChange(setCollapsed(widget.config, !collapsed));
  // A search-palette jump to an item this folded widget holds opens it, so the item can be shown.
  // A group opens only when no widget of that type stands on its own (GroupWidget's rule).
  const jump = usePendingJump();
  // biome-ignore lint/correctness/useExhaustiveDependencies: only a new jump opens the widget
  useEffect(() => {
    if (jump === null || !collapsed) return;
    const type = JUMP_WIDGET_TYPES[jump.kind];
    const holds = widget.type === type || (widget.type === GROUP_TYPE &&
      groupConfigOf(widget.config, RETIRED_WIDGET_TYPES).tabs.some((tab) => tab.type === type) &&
      document.querySelector(`.widget-frame[data-type="${type}"]`) === null);
    if (holds) onConfigChange(setCollapsed(widget.config, false));
  }, [jump]);
  // While editing, the head drags the widget instead.
  const onHeadClick = (event: MouseEvent<HTMLElement>) => {
    if (editing || !(event.target instanceof Element)) return;
    if (event.target.closest(HEAD_CONTROLS) || event.target.closest('.card-head')?.parentElement !== event.currentTarget) return;
    toggle();
  };
  const classes = ['widget-frame', editing ? 'is-editing' : null, collapsed ? 'is-collapsed' : null].filter(Boolean).join(' ');

  return (
    <Card
      as="article"
      fill
      className={classes}
      bodyClassName="widget-body"
      data-type={widget.type}
      style={size}
      aria-label={title}
      title={title}
      onClick={onHeadClick}
      actions={
        <>
          {!collapsed && <div className="widget-header-actions" ref={setHeaderActionsTarget} />}
          {editing && onMove !== undefined && moveTargets.length > 0 && (
            <select
              className="pill pill-select widget-move"
              aria-label={`${title} 다른 페이지로 옮기기`}
              title="다른 페이지로 옮기기"
              value=""
              onChange={(event) => { if (event.target.value !== '') onMove(event.target.value); }}
            >
              <option value="" disabled>옮기기</option>
              {moveTargets.map((page) => (
                <option key={page.id} value={page.id}>{page.name}</option>
              ))}
            </select>
          )}
          {editing && onRemove !== undefined && (
            <button type="button" className="pill pill-danger" onClick={onRemove}>
              삭제
            </button>
          )}
          <button
            type="button"
            className="icon-button widget-collapse"
            aria-expanded={!collapsed}
            aria-label={collapsed ? `${title} 펼치기` : `${title} 접기`}
            title={collapsed ? '펼치기' : '접기'}
            onClick={toggle}
          >
            <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
              <path d="M6 9l6 6 6-6" />
            </svg>
          </button>
        </>
      }
    >
      {collapsed ? null : Content === undefined ? (
        <p role="status">
          지원되지 않는 위젯 종류(‘{widget.type}’)입니다. 저장된 배치에는 그대로 남아 있으며, 삭제할 수 있습니다.
        </p>
      ) : (
        <WidgetBoundary title={title}>
          <Content instance={widget} onConfigChange={onConfigChange} headerActionsTarget={headerActionsTarget} />
        </WidgetBoundary>
      )}
    </Card>
  );
}
