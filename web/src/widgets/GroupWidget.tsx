import { type KeyboardEvent, useEffect, useId, useRef, useState } from 'react';
import { type JumpKind, usePendingJump } from '../lib/jump.ts';
import type { WidgetInstance } from '../lib/model.ts';
import { addTab, GROUP_TYPE, type GroupConfig, groupConfigOf, moveTab, removeTab, selectTab, setTabConfig } from './group.ts';
// The registry lists this widget too; the cycle is safe because both sides only use the other at render time.
import { createInstance, findWidget, RETIRED_WIDGET_TYPES, widgetDefinitions } from './registry.ts';
import type { WidgetProps } from './types.ts';
import { WidgetBoundary } from './WidgetBoundary.tsx';

const TAB_KEYS: Readonly<Record<string, (index: number, count: number) => number>> = {
  ArrowLeft: (index, count) => (index - 1 + count) % count,
  ArrowRight: (index, count) => (index + 1) % count,
  Home: () => 0,
  End: (_index, count) => count - 1,
};

/** The widget that shows each kind of search-palette jump. */
const JUMP_WIDGETS: Readonly<Record<JumpKind, string>> = { todo: 'todos', memo: 'memo' };

/**
 * The group widget: several widgets as tabs in one grid cell (most useful on a phone, where every
 * widget is a full-width row). Each tab is a full widget instance with its own config; the shown
 * tab is remembered in the group's config on this device.
 */
export function GroupWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const group = groupConfigOf(instance.config, RETIRED_WIDGET_TYPES);
  const [editing, setEditing] = useState(false);
  const tabs = useRef(new Map<string, HTMLButtonElement>());
  const id = useId();
  const save = (next: GroupConfig) => onConfigChange({ ...instance.config, tabs: next.tabs, active: next.active });
  const titleOf = (tab: WidgetInstance) => findWidget(tab.type)?.title ?? tab.type;

  // A palette jump to an item of a hidden tab shows that tab, unless the widget also stands on its own.
  const jump = usePendingJump();
  const jumpType = jump === null ? null : JUMP_WIDGETS[jump.kind];
  // biome-ignore lint/correctness/useExhaustiveDependencies: only a new jump switches the tab
  useEffect(() => {
    if (jumpType === null || editing) return;
    const shown = group.tabs.find((tab) => tab.id === group.active) ?? group.tabs[0];
    const target = group.tabs.find((tab) => tab.type === jumpType);
    if (target === undefined || shown?.type === jumpType) return;
    if (document.querySelector(`.widget-frame[data-type="${jumpType}"]`) !== null) return;
    save(selectTab(group, target.id));
  }, [jump]);

  if (editing || group.tabs.length === 0) {
    return (
      <div className="group-widget group-widget-editor">
        {group.tabs.length === 0 && <p className="card-note">한 칸에 탭으로 묶을 위젯을 넣으세요.</p>}
        {group.tabs.length > 0 && (
          <ol className="group-widget-list" aria-label="탭 순서">
            {group.tabs.map((tab, index) => (
              <li key={tab.id} className="group-widget-row">
                <span className="group-widget-row-title">{titleOf(tab)}</span>
                <button
                  type="button"
                  className="pill pill-quiet"
                  aria-label={`${titleOf(tab)} 앞으로`}
                  title="앞으로"
                  disabled={index === 0}
                  onClick={() => save(moveTab(group, tab.id, -1))}
                >
                  ↑
                </button>
                <button
                  type="button"
                  className="pill pill-quiet"
                  aria-label={`${titleOf(tab)} 뒤로`}
                  title="뒤로"
                  disabled={index === group.tabs.length - 1}
                  onClick={() => save(moveTab(group, tab.id, 1))}
                >
                  ↓
                </button>
                <button
                  type="button"
                  className="pill pill-danger"
                  aria-label={`${titleOf(tab)} 빼기`}
                  onClick={() => save(removeTab(group, tab.id))}
                >
                  빼기
                </button>
              </li>
            ))}
          </ol>
        )}
        <div className="actions">
          <select
            className="group-widget-add"
            aria-label="탭으로 넣을 위젯"
            value=""
            onChange={(event) => {
              const definition = findWidget(event.target.value);
              if (definition === undefined) return;
              // A new group opens on this list; keep it open so more widgets can go in.
              setEditing(true);
              save(addTab(group, createInstance(definition)));
            }}
          >
            <option value="" disabled>
              위젯 넣기
            </option>
            {widgetDefinitions.filter((definition) => definition.type !== GROUP_TYPE).map((definition) => (
              <option key={definition.type} value={definition.type}>
                {definition.title}
              </option>
            ))}
          </select>
          {group.tabs.length > 0 && (
            <button type="button" className="pill pill-primary" onClick={() => setEditing(false)}>
              완료
            </button>
          )}
        </div>
      </div>
    );
  }

  const active = group.tabs.find((tab) => tab.id === group.active) ?? group.tabs[0];
  if (active === undefined) return null;
  const definition = findWidget(active.type);
  const Content = definition?.component;

  const show = (tabId: string) => {
    save(selectTab(group, tabId));
    tabs.current.get(tabId)?.focus();
  };
  const onTabKey = (event: KeyboardEvent<HTMLDivElement>) => {
    const next = TAB_KEYS[event.key];
    const index = group.tabs.findIndex((tab) => tab.id === active.id);
    const target = next === undefined ? undefined : group.tabs[next(index, group.tabs.length)];
    if (target === undefined) return;
    event.preventDefault();
    show(target.id);
  };

  return (
    <div className="group-widget">
      <div className="group-widget-bar">
        <div className="group-widget-tabs" role="tablist" aria-label="묶은 위젯" onKeyDown={onTabKey}>
          {group.tabs.map((tab) => (
            <button
              key={tab.id}
              ref={(element) => {
                if (element === null) tabs.current.delete(tab.id);
                else tabs.current.set(tab.id, element);
              }}
              type="button"
              role="tab"
              id={`${id}-tab-${tab.id}`}
              aria-selected={tab.id === active.id}
              aria-controls={`${id}-panel`}
              tabIndex={tab.id === active.id ? 0 : -1}
              className="group-widget-tab"
              data-type={tab.type}
              onClick={() => show(tab.id)}
            >
              {titleOf(tab)}
            </button>
          ))}
        </div>
        <button
          type="button"
          className="group-widget-edit"
          aria-label="탭 편집"
          title="탭 편집"
          onClick={() => setEditing(true)}
        >
          <svg viewBox="0 0 24 24" width="16" height="16" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" aria-hidden="true">
            <path d="M4 7h10M4 12h16M4 17h7M18 4v6M15 7h6" />
          </svg>
        </button>
      </div>
      <div
        className="group-widget-panel widget-body"
        role="tabpanel"
        id={`${id}-panel`}
        aria-labelledby={`${id}-tab-${active.id}`}
      >
        {Content === undefined ? (
          <p role="status">지원되지 않는 위젯 종류(‘{active.type}’)입니다. 탭 편집에서 뺄 수 있습니다.</p>
        ) : (
          <WidgetBoundary key={active.id} title={definition?.title ?? active.type}>
            <Content
              key={active.id}
              instance={active}
              onConfigChange={(config) => save(setTabConfig(group, active.id, config))}
              headerActionsTarget={headerActionsTarget}
            />
          </WidgetBoundary>
        )}
      </div>
    </div>
  );
}
