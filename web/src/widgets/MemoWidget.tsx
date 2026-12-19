import { type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from 'react';
import { createMemoSection, deleteMemoSection, updateMemoSection } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { finishJump, revealElement, useJump } from '../lib/jump.ts';
import { moveItem } from '../lib/links.ts';
import { requestRefresh } from '../lib/refresh.ts';
import type { MemoSection } from '../lib/model.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { errorMessage, SaveMessage, type SaveState } from './SaveStatus.tsx';
import { clickRow, keepExisting, MEMO_LIST, type MemoView, memoPreview } from './memoView.ts';

/**
 * Runs a server write, then re-fetches the memo cache. Resolves null when
 * the write failed (nothing was saved), otherwise whether the re-fetch worked.
 */
async function writeThenRefresh(
  write: () => Promise<unknown>,
  setState: (state: SaveState) => void,
): Promise<boolean | null> {
  setState({ kind: 'saving' });
  try {
    await write();
  } catch (err) {
    setState({ kind: 'failed', message: errorMessage(err) });
    return null;
  }
  const refreshed = await requestRefresh('memo');
  setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
  return refreshed;
}

/**
 * Memo sections as rows (name, then the first lines of the text) with a handle,
 * like the links widget. Clicking a row opens it for reading, the read view's
 * edit button opens the editor, and the handle only reorders.
 * Every change is a server write; only a successful write counts as saved.
 */
export function MemoWidget() {
  const cached = useCached(caches.memo);
  const [newName, setNewName] = useState('');
  const [adding, setAdding] = useState(false);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [storedView, setView] = useState<MemoView>(MEMO_LIST);
  const [pending, setPending] = useState<MemoSection[] | null>(null);
  const listRef = useRef<HTMLUListElement>(null);

  useEffect(() => {
    void requestRefresh('memo');
  }, []);

  const sections = pending ?? cached.data ?? [];
  const busy = state.kind === 'saving';
  const view = keepExisting(storedView, sections.map((section) => section.id));

  // A search-palette jump opens the section for reading (unless another one is being edited) and shows it.
  const jump = useJump('memo');
  const jumpFound = jump !== null && sections.some((section) => section.id === jump.id);
  // biome-ignore lint/correctness/useExhaustiveDependencies: runs once the jumped-to section is listed
  useEffect(() => {
    if (jump === null || !jumpFound) return;
    finishJump(jump);
    if (view.kind !== 'edit') setView({ kind: 'read', id: jump.id });
    // After the read view rendered; not cancelled, since finishing the jump re-runs this effect.
    requestAnimationFrame(() => {
      const row = listRef.current?.querySelector(`[data-memo-id="${jump.id}"]`);
      if (row) revealElement(row);
    });
  }, [jump, jumpFound]);

  // Rows keep their DOM order while dragging (moving the captured handle would
  // drop pointer capture); the drop position is shown as a line instead.
  function rowClass(index: number): string {
    const row = 'links-widget-row memo-row';
    if (drag?.moved !== true) return row;
    if (index === drag.data.from) return `${row} dragging`;
    if (index !== drag.data.over) return row;
    return drag.data.over < drag.data.from ? `${row} drop-above` : `${row} drop-below`;
  }

  async function add() {
    const name = newName.trim();
    if (name === '') {
      setState({ kind: 'failed', message: '섹션 이름을 입력하세요.' });
      return;
    }
    const result = await writeThenRefresh(() => createMemoSection(name), setState);
    if (result !== null) {
      setNewName('');
      setAdding(false);
    }
  }

  async function move(from: number, to: number) {
    const section = sections[from];
    if (section === undefined || from === to) return;
    setPending(moveItem(sections, from, to));
    await writeThenRefresh(() => updateMemoSection(section.id, { position: to }), setState);
    setPending(null);
  }

  function rowAt(clientY: number): number {
    const items = Array.from(listRef.current?.children ?? []);
    const index = items.findIndex((item) => {
      const rect = item.getBoundingClientRect();
      return clientY < rect.top + rect.height / 2;
    });
    return index === -1 ? items.length - 1 : index;
  }

  const pointer = usePointerDrag<{ from: number; over: number }>({
    threshold: 4,
    axis: 'y',
    capture: 'down',
    onMove: (press, event) => press.moved ? { ...press.data, over: rowAt(event.clientY) } : press.data,
    onEnd: (press) => {
      if (press.moved) void move(press.data.from, press.data.over);
    },
  });
  const drag = pointer.drag;

  function onPointerDown(event: PointerEvent<HTMLButtonElement>, index: number) {
    if (busy || view.kind === 'edit') return;
    pointer.start(event, () => ({ from: index, over: index }));
  }

  function onHandleKey(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const target = event.key === 'ArrowUp' ? index - 1 : event.key === 'ArrowDown' ? index + 1 : null;
    if (target === null || target < 0 || target >= sections.length || busy) return;
    event.preventDefault();
    void move(index, target);
  }

  return (
    <div className="memo-widget">
      <CacheStatus cached={cached} />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 메모를 가져오지 않았습니다.</CardState>}
      {cached.data !== null && sections.length === 0 && <CardState kind="empty">메모 섹션이 없습니다. 아래에서 추가하세요.</CardState>}
      <ul ref={listRef} className="links-widget-list" aria-label="메모">
        {sections.map((section, index) => {
          if (view.kind === 'edit' && view.id === section.id) {
            return (
              <li key={section.id} className="links-widget-row editing" data-memo-id={section.id}>
                <SectionEditor section={section} onClose={() => setView({ kind: 'read', id: section.id })} />
              </li>
            );
          }
          const reading = view.kind === 'read' && view.id === section.id;
          const preview = memoPreview(section.body);
          const bodyId = `memo-body-${section.id}`;
          return (
            <li key={section.id} className={reading ? `${rowClass(index)} open` : rowClass(index)} data-memo-id={section.id}>
              <button
                type="button"
                className="memo-section-open"
                aria-expanded={reading}
                aria-controls={preview === '' ? undefined : bodyId}
                title={reading ? '접기' : '눌러서 읽기'}
                onClick={() => setView(clickRow(view, section.id))}
              >
                <strong className="memo-section-name">{section.name}</strong>
                {preview !== '' && (
                  <span id={bodyId} className="memo-section-body">
                    {reading ? section.body : preview}
                  </span>
                )}
                {preview === '' && reading && <span className="memo-section-body empty">내용이 없습니다.</span>}
              </button>
              <button
                type="button"
                className="links-widget-handle"
                aria-label={`${section.name} 순서 변경 (끌거나 위·아래 화살표)`}
                title="끌어서 순서 변경"
                disabled={busy}
                onPointerDown={(event) => onPointerDown(event, index)}
                onKeyDown={(event) => onHandleKey(event, index)}
              >
                =
              </button>
              {reading && (
                <div className="actions memo-read-actions">
                  <button
                    type="button"
                    className="pill pill-quiet"
                    disabled={busy}
                    onClick={() => setView({ kind: 'edit', id: section.id })}
                  >
                    수정
                  </button>
                  <button type="button" className="pill pill-quiet" onClick={() => setView(MEMO_LIST)}>
                    닫기
                  </button>
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {adding ? (
        <form
          className="memo-add"
          onSubmit={(event) => {
            event.preventDefault();
            void add();
          }}
        >
          <input
            aria-label="새 섹션 이름"
            placeholder="새 섹션 이름"
            value={newName}
            disabled={busy}
            onChange={(event) => setNewName(event.target.value)}
          />
          <div className="actions">
            <button type="submit" className="pill pill-primary" disabled={busy}>추가</button>
            <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => {
              setAdding(false);
              setNewName('');
              setState({ kind: 'idle' });
            }}>취소</button>
          </div>
        </form>
      ) : (
        <div className="actions">
          <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => setAdding(true)}>섹션 추가</button>
        </div>
      )}
      <SaveMessage state={state} />
    </div>
  );
}

/** Edit form for one section: name, text, save, delete. Unsaved input stays when a write fails. */
function SectionEditor({ section, onClose }: { section: MemoSection; onClose: () => void }) {
  const [name, setName] = useState(section.name);
  const [body, setBody] = useState(section.body);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [confirmingDelete, setConfirmingDelete] = useState(false);
  const busy = state.kind === 'saving';

  async function save() {
    const trimmed = name.trim();
    if (trimmed === '') {
      setState({ kind: 'failed', message: '섹션 이름이 비어 있습니다.' });
      return;
    }
    const change: { name?: string; body?: string } = {};
    if (trimmed !== section.name) change.name = trimmed;
    if (body !== section.body) change.body = body;
    if (change.name === undefined && change.body === undefined) {
      onClose();
      return;
    }
    const result = await writeThenRefresh(() => updateMemoSection(section.id, change), setState);
    if (result === true) onClose();
  }

  async function remove() {
    setConfirmingDelete(false);
    await writeThenRefresh(() => deleteMemoSection(section.id), setState);
  }

  return (
    <form
      className="memo-section"
      aria-label={`메모 섹션 ${section.name}`}
      onSubmit={(event) => {
        event.preventDefault();
        void save();
      }}
    >
      <div className="memo-section-head">
        <input aria-label="섹션 이름" value={name} disabled={busy} onChange={(event) => setName(event.target.value)} />
      </div>
      <textarea
        aria-label={`${section.name} 내용`}
        rows={5}
        value={body}
        disabled={busy}
        onChange={(event) => setBody(event.target.value)}
      />
      <div className="actions">
        <button type="submit" className="pill pill-primary" disabled={busy}>
          {busy ? '저장 중…' : '저장'}
        </button>
        {confirmingDelete ? (
          <>
            <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => void remove()}>
              삭제 확인
            </button>
            <button type="button" className="pill pill-quiet" onClick={() => setConfirmingDelete(false)}>
              삭제 취소
            </button>
          </>
        ) : (
          <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => setConfirmingDelete(true)}>
            삭제
          </button>
        )}
        <button type="button" className="pill pill-quiet" disabled={busy} onClick={onClose}>
          닫기
        </button>
      </div>
      <SaveMessage state={state} />
    </form>
  );
}
