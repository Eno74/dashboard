import {
  type ClipboardEvent,
  type FormEvent,
  type KeyboardEvent,
  type PointerEvent,
  useEffect,
  useRef,
  useState,
} from 'react';
import { putLinks } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { isWebUrl, moveItem, validateLinks } from '../lib/links.ts';
import type { Link } from '../lib/model.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { LinkIcon } from './LinkIcon.tsx';
import { LinkIconField } from './LinkIconField.tsx';
import { linkDot } from './linkStatus.ts';
import { firstImage, iconFromFile } from './linkIconImage.ts';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';

const EMPTY_LINK: Link = { title: '', url: '', home: true, icon: '', monitor: true };

/** Which form is open: an existing row by index, or the new-link form. */
type Editing = { kind: 'row'; index: number } | { kind: 'new' } | null;

/**
 * Dashboard link list. Each row is favicon, link and a handle: dragging the
 * handle reorders, clicking it opens the edit form. Every change is one PUT of
 * the whole list; the list on screen only stays changed once the server accepted it.
 */
export function LinksWidget() {
  const cached = useCached(caches.links);
  const statuses = useCached(caches.linkStatus);
  const [pending, setPending] = useState<Link[] | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [editing, setEditing] = useState<Editing>(null);
  const [form, setForm] = useState<Link>(EMPTY_LINK);
  const [iconProblem, setIconProblem] = useState<string | null>(null);
  const [iconBusy, setIconBusy] = useState(false);
  const listRef = useRef<HTMLUListElement>(null);

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  // The server checks every few minutes; the page reads its results about once a minute while this is shown.
  useEffect(() => {
    const stop = trackRefreshTarget('linkStatus', {});
    void requestRefresh('linkStatus');
    return stop;
  }, []);

  const links = pending ?? cached.data ?? [];
  const statusByUrl = new Map((statuses.data ?? []).map((status) => [status.url, status]));
  const now = Date.now();
  // Rows keep their DOM order while dragging (moving the captured handle would
  // drop pointer capture); the drop position is shown as a line instead.
  function rowClass(index: number): string {
    if (drag?.moved !== true) return 'links-widget-row';
    if (index === drag.data.from) return 'links-widget-row dragging';
    if (index !== drag.data.over) return 'links-widget-row';
    return drag.data.over < drag.data.from ? 'links-widget-row drop-above' : 'links-widget-row drop-below';
  }
  const saving = state.kind === 'saving';
  const formBusy = saving || iconBusy;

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
    setIconProblem(null);
    // A link cached before the flag existed has no home; it is on the start screen.
    // Its icon stays undefined, so saving keeps whatever icon the server has for it.
    const link = next?.kind === 'row' ? links[next.index] : undefined;
    setForm(link ? { ...link, home: link.home !== false, monitor: link.monitor !== false } : EMPTY_LINK);
  }

  /** Turns a pasted, dropped or chosen image into the form's icon. */
  async function takeImage(file: File | undefined) {
    if (file === undefined) {
      setIconProblem('이미지 파일이 아닙니다.');
      return;
    }
    setIconBusy(true);
    try {
      const icon = await iconFromFile(file);
      setForm((current) => ({ ...current, icon }));
      setIconProblem(null);
    } catch (err) {
      setIconProblem(errorMessage(err));
    } finally {
      setIconBusy(false);
    }
  }

  /** Ctrl+V anywhere in the form: an image becomes the icon, text pastes as usual. */
  function onPaste(event: ClipboardEvent<HTMLFormElement>) {
    const file = firstImage(event.clipboardData.files);
    if (file === undefined || formBusy) return;
    event.preventDefault();
    void takeImage(file);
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

  const pointer = usePointerDrag<{ from: number; over: number }>({
    threshold: 4,
    axis: 'y',
    capture: 'down',
    onMove: (press, event) => press.moved ? { ...press.data, over: rowAt(event.clientY) } : press.data,
    onEnd: (press) => {
      if (press.moved && press.data.over !== press.data.from) {
        void commit(moveItem(links, press.data.from, press.data.over));
      }
    },
  });
  const drag = pointer.drag;

  function onPointerDown(event: PointerEvent<HTMLButtonElement>, index: number) {
    if (saving || editing !== null) return;
    pointer.start(event, () => ({ from: index, over: index }));
  }

  function onHandleKey(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const target = event.key === 'ArrowUp' ? index - 1 : event.key === 'ArrowDown' ? index + 1 : null;
    if (target === null || target < 0 || target >= links.length || saving) return;
    event.preventDefault();
    void commit(moveItem(links, index, target));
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
      <label className="links-widget-home">
        <input
          type="checkbox"
          checked={form.home}
          disabled={saving}
          onChange={(event) => setForm({ ...form, home: event.target.checked })}
        />
        메인화면 바로가기
      </label>
      <label className="links-widget-home">
        <input
          type="checkbox"
          checked={form.monitor}
          disabled={saving}
          onChange={(event) => setForm({ ...form, monitor: event.target.checked })}
        />
        서버가 주기적으로 접속 확인
      </label>
      <LinkIconField
        url={form.url.trim()}
        title={form.title}
        icon={form.icon}
        disabled={formBusy}
        problem={iconProblem}
        onImage={(file) => void takeImage(file)}
        onReset={() => {
          setForm({ ...form, icon: '' });
          setIconProblem(null);
        }}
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
                <form className="links-widget-form" onSubmit={submit} onPaste={onPaste}>
                  {formFields}
                  <div className="actions">
                    <button type="submit" className="pill pill-primary" disabled={formBusy}>
                      저장
                    </button>
                    <button type="button" className="pill pill-quiet" disabled={saving} onClick={() => void remove(index)}>
                      삭제
                    </button>
                    <button type="button" className="pill pill-quiet" disabled={saving} onClick={() => setEditing(null)}>
                      취소
                    </button>
                  </div>
                </form>
              </li>
            );
          }
          const dot = linkDot(link.monitor !== false, statusByUrl.get(link.url), now);
          return (
            // biome-ignore lint/suspicious/noArrayIndexKey: the list is replaced as a whole and has no id
            <li key={`${index}:${link.url}`} className={rowClass(index)}>
              {isWebUrl(link.url) ? (
                <a href={link.url} target="_blank" rel="noopener noreferrer">
                  <LinkIcon key={`${link.url} ${link.icon ?? ''}`} url={link.url} title={link.title} icon={link.icon} />
                  <span className="link-title">{link.title}</span>
                </a>
              ) : (
                <span className="links-widget-invalid" title="주소가 올바르지 않아 열 수 없습니다">
                  {link.title}
                </span>
              )}
              <span className="links-widget-status" data-state={dot.kind} role="img" aria-label={dot.label} title={dot.label} />
              <button
                type="button"
                className="links-widget-handle"
                aria-label={`${link.title} 수정 (끌거나 위·아래 화살표로 순서 변경)`}
                title="끌어서 순서 변경, 눌러서 수정"
                disabled={saving}
                onPointerDown={(event) => onPointerDown(event, index)}
                onKeyDown={(event) => onHandleKey(event, index)}
                onClick={(event) => {
                  if (!pointer.consumeClick(event)) open({ kind: 'row', index });
                }}
              >
                =
              </button>
            </li>
          );
        })}
      </ul>
      {editing?.kind === 'new' ? (
        <form className="links-widget-form" onSubmit={submit} onPaste={onPaste}>
          {formFields}
          <div className="actions">
            <button type="submit" className="pill pill-primary" disabled={formBusy}>
              추가
            </button>
            <button type="button" className="pill pill-quiet" disabled={saving} onClick={() => setEditing(null)}>
              취소
            </button>
          </div>
        </form>
      ) : (
        <div className="actions">
          <button type="button" className="pill pill-quiet" disabled={saving} onClick={() => open({ kind: 'new' })}>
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
