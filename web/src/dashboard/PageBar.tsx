import { type KeyboardEvent, useEffect, useRef, useState } from 'react';
import type { DashboardPage } from '../lib/model.ts';
import { PAGE_NAME_MAX, pageName } from '../lib/pages.ts';
import { useConfirm } from '../widgets/Popup.tsx';

/** Id of the grid container the tabs control. */
export const PAGE_PANEL_ID = 'dashboard-page-panel';

const TAB_KEYS: Readonly<Record<string, (index: number, count: number) => number>> = {
  ArrowLeft: (index, count) => (index - 1 + count) % count,
  ArrowRight: (index, count) => (index + 1) % count,
  Home: () => 0,
  End: (_index, count) => count - 1,
};

interface Props {
  pages: readonly DashboardPage[];
  active: string;
  editing: boolean;
  onSelect: (id: string) => void;
  /** Adds a page with this name, shows it and returns its id. */
  onAdd: (name: string) => string;
  onRename: (id: string, name: string) => void;
  onMove: (id: string, delta: number) => void;
  onRemove: (id: string) => void;
}

export function tabId(pageId: string): string {
  return `dashboard-page-tab-${pageId}`;
}

/**
 * Tabs of the dashboard pages, shown once there is more than one page or while editing. While
 * editing, the shown page can be renamed, moved along the tabs or removed, and a page added.
 */
export function PageBar({ pages, active, editing, onSelect, onAdd, onRename, onMove, onRemove }: Props) {
  const tabs = useRef(new Map<string, HTMLButtonElement>());
  // The name field of a page just added takes the focus, so it can be named at once.
  const [named, setNamed] = useState<string | null>(null);
  const [confirm, confirmDialog] = useConfirm();
  const index = Math.max(0, pages.findIndex((page) => page.id === active));
  const page = pages[index];
  if (page === undefined || (pages.length < 2 && !editing)) return null;

  const onTabKey = (event: KeyboardEvent<HTMLButtonElement>, from: number) => {
    const to = TAB_KEYS[event.key]?.(from, pages.length);
    const next = to === undefined ? undefined : pages[to];
    if (next === undefined) return;
    event.preventDefault();
    onSelect(next.id);
    tabs.current.get(next.id)?.focus();
  };

  const remove = async () => {
    const count = page.widgets.length;
    const message = count === 0 ? `'${page.name}' 페이지를 지울까요?` : `'${page.name}' 페이지와 위젯 ${count}개를 지울까요?`;
    if (await confirm({ title: '페이지 삭제', message, confirmLabel: '삭제', danger: true })) onRemove(page.id);
  };

  return (
    <nav className="dashboard-pages" aria-label="대시보드 페이지">
      <div className="page-tabs dashboard-page-tabs" role="tablist" aria-label="대시보드 페이지">
        {pages.map((candidate, position) => (
          <button
            key={candidate.id}
            ref={(element) => {
              if (element === null) tabs.current.delete(candidate.id);
              else tabs.current.set(candidate.id, element);
            }}
            type="button"
            role="tab"
            id={tabId(candidate.id)}
            aria-selected={candidate.id === page.id}
            aria-controls={PAGE_PANEL_ID}
            tabIndex={candidate.id === page.id ? 0 : -1}
            className="page-tab"
            onClick={() => onSelect(candidate.id)}
            onKeyDown={(event) => onTabKey(event, position)}
          >
            {candidate.name}
          </button>
        ))}
      </div>
      {editing && (
        <div className="dashboard-page-tools">
          <PageNameField key={page.id} page={page} focus={named === page.id} onRename={onRename} />
          <button
            type="button"
            className="pill pill-quiet"
            aria-label={`${page.name} 페이지 앞으로`}
            title="앞으로"
            disabled={index === 0}
            onClick={() => onMove(page.id, -1)}
          >
            ←
          </button>
          <button
            type="button"
            className="pill pill-quiet"
            aria-label={`${page.name} 페이지 뒤로`}
            title="뒤로"
            disabled={index === pages.length - 1}
            onClick={() => onMove(page.id, 1)}
          >
            →
          </button>
          <button type="button" className="pill pill-danger" disabled={pages.length < 2} onClick={() => void remove()}>
            페이지 삭제
          </button>
          <button type="button" className="pill" onClick={() => setNamed(onAdd(`페이지 ${pages.length + 1}`))}>
            + 페이지
          </button>
        </div>
      )}
      {confirmDialog}
    </nav>
  );
}

/** The shown page's name; saved on Enter or leaving the field, Escape and a blank name keep the old one. */
function PageNameField({ page, focus, onRename }: { page: DashboardPage; focus: boolean; onRename: (id: string, name: string) => void }) {
  const [draft, setDraft] = useState(page.name);
  const field = useRef<HTMLInputElement>(null);
  // biome-ignore lint/correctness/useExhaustiveDependencies: only when the field first shows
  useEffect(() => {
    if (!focus) return;
    field.current?.focus();
    field.current?.select();
  }, []);
  const commit = () => {
    const name = pageName(draft);
    if (name === null) setDraft(page.name);
    else if (name !== page.name) onRename(page.id, name);
  };
  return (
    <input
      ref={field}
      className="field dashboard-page-name"
      aria-label="페이지 이름"
      value={draft}
      maxLength={PAGE_NAME_MAX}
      onChange={(event) => setDraft(event.target.value)}
      onBlur={commit}
      onKeyDown={(event) => {
        if (event.key === 'Enter') event.currentTarget.blur();
        if (event.key === 'Escape') setDraft(page.name);
      }}
    />
  );
}
