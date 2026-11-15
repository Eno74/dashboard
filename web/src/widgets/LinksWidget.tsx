import { type FormEvent, type KeyboardEvent, type PointerEvent, useEffect, useRef, useState } from 'react';
import { putLinks } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { isWebUrl, validateLinks } from '../lib/links.ts';
import type { Link } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { LinkIcon } from './LinkIcon.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';

/** Pointer travel (px) before a press on the handle becomes a drag instead of a click. */
const DRAG_THRESHOLD = 4;

/** Which form is open: an existing row by index, or the new-link form. */
type Editing = { kind: 'row'; index: number } | { kind: 'new' } | null;

interface Drag {
  pointerId: number;
  from: number;
  over: number;
  startY: number;
  moved: boolean;
}

function moveItem<T>(items: readonly T[], from: number, to: number): T[] {
  const next = [...items];
  const [moved] = next.splice(from, 1);
  if (moved !== undefined) next.splice(to, 0, moved);
  return next;
}

/**
 * Dashboard link list. Each row is favicon, link and a handle: dragging the
 * handle reorders, clicking it opens the edit form. Every change is one PUT of
 * the whole list; the list on screen only stays changed once the server accepted it.
 */
export function LinksWidget() {
  const cached = useCached(caches.links);
  const [pending, setPending] = useState<Link[] | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [editing, setEditing] = useState<Editing>(null);
  const [form, setForm] = useState<Link>({ title: '', url: '' });
  const [drag, setDrag] = useState<Drag | null>(null);
  const listRef = useRef<HTMLUListElement>(null);
  // A drag ends with a click event on the handle; this swallows it.
  const suppressClick = useRef(false);

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  const links = pending ?? cached.data ?? [];
  // Rows keep their DOM order while dragging (moving the captured handle would
  // drop pointer capture); the drop position is shown as a line instead.
  function rowClass(index: number): string {
    if (drag?.moved !== true) return 'links-widget-row';
    if (index === drag.from) return 'links-widget-row dragging';
    if (index !== drag.over) return 'links-widget-row';
    return drag.over < drag.from ? 'links-widget-row drop-above' : 'links-widget-row drop-below';
  }
  const saving = state.kind === 'saving';

  /** Saves the whole list. Returns false when it was rejected, so a form can stay open. */
  async function commit(next: Link[]): Promise<boolean> {
    const checked = validateLinks(next);
    if ('error' in checked) {
      setState({ kind: 'failed', message: checked.error });
      return false;
    }
    setPending(checked.links);
    setState({ kind: 'saving' });
    try {
      await putLinks(checked.links);
    } catch (err) {
      setPending(null);
      setState({ kind: 'failed', message: errorMessage(err) });
      return false;
    }
    const refreshed = await requestRefresh('links');
    if (refreshed) setPending(null);
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    return true;
  }

  function open(next: Editing) {
    setEditing(next);
    setForm(next?.kind === 'row' ? (links[next.index] ?? { title: '', url: '' }) : { title: '', url: '' });
  }

  async function submit(event: FormEvent) {
    event.preventDefault();
    if (editing === null) return;
    const next =
      editing.kind === 'new' ? [...links, form] : links.map((link, i) => (i === editing.index ? form : link));
    if (await commit(next)) setEditing(null);
  }

  async function remove(index: number) {
    if (await commit(links.filter((_, i) => i !== index))) setEditing(null);
  }

  function rowAt(clientY: number): number {
    const items = Array.from(listRef.current?.children ?? []);
    const index = items.findIndex((item) => {
      const rect = item.getBoundingClientRect();
      return clientY < rect.top + rect.height / 2;
    });
    return index === -1 ? items.length - 1 : index;
  }

  function onPointerDown(event: PointerEvent<HTMLButtonElement>, index: number) {
    if (saving || editing !== null || event.button !== 0) return;
    event.currentTarget.setPointerCapture(event.pointerId);
    setDrag({ pointerId: event.pointerId, from: index, over: index, startY: event.clientY, moved: false });
  }

  function onPointerMove(event: PointerEvent<HTMLButtonElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    const moved = drag.moved || Math.abs(event.clientY - drag.startY) > DRAG_THRESHOLD;
    if (!moved) return;
    const over = rowAt(event.clientY);
    if (!drag.moved || over !== drag.over) setDrag({ ...drag, moved: true, over });
  }

  function onPointerUp(event: PointerEvent<HTMLButtonElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    setDrag(null);
    if (!drag.moved) return;
    suppressClick.current = true;
    if (drag.over !== drag.from) void commit(moveItem(links, drag.from, drag.over));
  }

  function onHandleKey(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const target = event.key === 'ArrowUp' ? index - 1 : event.key === 'ArrowDown' ? index + 1 : null;
    if (target === null || target < 0 || target >= links.length || saving) return;
    event.preventDefault();
    void commit(moveItem(links, index, target));
  }

  function onHandleClick(index: number) {
    if (suppressClick.current) {
      suppressClick.current = false;
      return;
    }
    open({ kind: 'row', index });
  }

  const formFields = (
    <>
      <input
        aria-label="링크 이름"
        placeholder="이름"
        value={form.title}
        disabled={saving}
        onChange={(event) => setForm({ ...form, title: event.target.value })}
      />
      <input
        aria-label="링크 주소"
        placeholder="https://"
        type="url"
        value={form.url}
        disabled={saving}
        onChange={(event) => setForm({ ...form, url: event.target.value })}
      />
    </>
  );

  return (
    <div className="links-widget">
      <ul ref={listRef} className="links-widget-list" aria-label="링크">
        {links.map((link, index) => {
          if (editing?.kind === 'row' && editing.index === index) {
            return (
              // biome-ignore lint/suspicious/noArrayIndexKey: the list is replaced as a whole and has no id
              <li key={`${index}:${link.url}`} className="links-widget-row editing">
                <form className="links-widget-form" onSubmit={submit}>
                  {formFields}
                  <div className="actions">
                    <button type="submit" disabled={saving}>
                      저장
                    </button>
                    <button type="button" disabled={saving} onClick={() => void remove(index)}>
                      삭제
                    </button>
                    <button type="button" disabled={saving} onClick={() => setEditing(null)}>
                      취소
                    </button>
                  </div>
                </form>
              </li>
            );
          }
          return (
            // biome-ignore lint/suspicious/noArrayIndexKey: the list is replaced as a whole and has no id
            <li key={`${index}:${link.url}`} className={rowClass(index)}>
              {isWebUrl(link.url) ? (
                <a href={link.url} rel="noopener noreferrer">
                  <LinkIcon key={link.url} url={link.url} title={link.title} />
                  <span className="link-title">{link.title}</span>
                </a>
              ) : (
                <span className="links-widget-invalid" title="주소가 올바르지 않아 열 수 없습니다">
                  {link.title}
                </span>
              )}
              <button
                type="button"
                className="links-widget-handle"
                aria-label={`${link.title} 수정 (끌거나 위·아래 화살표로 순서 변경)`}
                title="끌어서 순서 변경, 눌러서 수정"
                disabled={saving}
                onPointerDown={(event) => onPointerDown(event, index)}
                onPointerMove={onPointerMove}
                onPointerUp={onPointerUp}
                onPointerCancel={() => setDrag(null)}
                onKeyDown={(event) => onHandleKey(event, index)}
                onClick={() => onHandleClick(index)}
              >
                =
              </button>
            </li>
          );
        })}
      </ul>
      {editing?.kind === 'new' ? (
        <form className="links-widget-form" onSubmit={submit}>
          {formFields}
          <div className="actions">
            <button type="submit" disabled={saving}>
              추가
            </button>
            <button type="button" disabled={saving} onClick={() => setEditing(null)}>
              취소
            </button>
          </div>
        </form>
      ) : (
        <div className="actions">
          <button type="button" disabled={saving} onClick={() => open({ kind: 'new' })}>
            링크 추가
          </button>
        </div>
      )}
      <CacheStatus cached={cached} />
      {saving && <Toast>링크를 서버에 저장하는 중입니다…</Toast>}
      <SaveMessage state={state} />
    </div>
  );
}
