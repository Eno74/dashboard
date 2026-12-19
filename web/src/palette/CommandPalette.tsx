import { type KeyboardEvent, type ReactNode, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { caches, getTimetableCache } from '../lib/cache.ts';
import { requestJump } from '../lib/jump.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { DASHBOARD_HASH, pageHash } from '../lib/route.ts';
import { useCached } from '../lib/useCached.ts';
import { openEclassCourse } from '../widgets/eclassCourses.ts';
import {
  KIND_LABELS,
  moveActive,
  type PaletteAction,
  paletteItems,
  type Shortcut,
  searchPalette,
  shortcutOf,
} from './paletteItems.ts';

const SHORTCUTS: readonly { keys: readonly string[]; action: string }[] = [
  { keys: ['/', 'Ctrl K', '⌘ K'], action: '빠른 검색 열기' },
  { keys: ['↑', '↓'], action: '검색 결과 이동' },
  { keys: ['Enter'], action: '열기 · 위젯에서 보기' },
  { keys: ['Esc'], action: '닫기' },
  { keys: ['?'], action: '단축키 도움말' },
];

function run(action: PaletteAction): void {
  switch (action.kind) {
    case 'hash':
      location.hash = action.hash;
      return;
    case 'url':
      window.open(action.url, '_blank', 'noopener,noreferrer');
      return;
    case 'course':
      openEclassCourse(action.id);
      return;
    case 'jump':
      requestJump(action.target);
      if (pageHash(location.hash) !== DASHBOARD_HASH) location.hash = DASHBOARD_HASH;
  }
}

/**
 * The global keyboard shortcuts of every view: '/' or Ctrl/⌘+K opens the search palette over
 * links, eclass courses, todos, memos and pages; '?' lists the shortcuts. Keys typed into a text
 * field are left alone.
 */
export function CommandPalette() {
  const [open, setOpen] = useState<Shortcut | null>(null);

  useEffect(() => {
    const onKey = (event: globalThis.KeyboardEvent) => {
      if (event.defaultPrevented) return;
      const shortcut = shortcutOf(event);
      if (shortcut === null) return;
      event.preventDefault();
      setOpen(shortcut);
    };
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  }, []);

  if (open === 'palette') return <PaletteDialog onClose={() => setOpen(null)} />;
  if (open === 'help') return <HelpDialog onClose={() => setOpen(null)} />;
  return null;
}

/**
 * A modal <dialog> shown while mounted: the browser keeps focus inside it, closes it on Escape
 * and, closed before it leaves the page, returns focus to where it was.
 */
function Modal({ className, label, onClose, children }: {
  className: string;
  label: string;
  onClose: () => void;
  children: ReactNode;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    return () => dialog?.close();
  }, []);
  return (
    // biome-ignore lint/a11y/useKeyWithClickEvents: the backdrop press mirrors Escape, which the dialog handles itself
    <dialog
      ref={ref}
      className={`palette-modal ${className}`}
      aria-label={label}
      // The close event is queued: one from a close() the cleanup made before showing it again
      // (StrictMode's second mount) arrives while the dialog is open again.
      onClose={(event) => { if (!event.currentTarget.open) onClose(); }}
      // The dialog has no padding: a press on itself is a press on the backdrop around the panel.
      onClick={(event) => { if (event.target === event.currentTarget) onClose(); }}
    >
      {children}
    </dialog>
  );
}

function PaletteDialog({ onClose }: { onClose: () => void }) {
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const listId = useId();
  const listRef = useRef<HTMLDivElement>(null);

  const links = useCached(caches.links).data;
  const timetableSettings = useCached(caches.timetableSettings).data;
  const semester = timetableSettings?.semester ?? null;
  const timetable = useCached(semester === null ? null : getTimetableCache(semester)).data;
  const todos = useCached(caches.todos).data;
  const memos = useCached(caches.memo).data;

  // The palette lists this browser's cached copies at once, then whatever the server answers.
  useEffect(() => {
    for (const target of ['links', 'todos', 'memo', 'timetableSettings'] as const) void requestRefresh(target);
  }, []);
  useEffect(() => {
    if (semester !== null) void requestRefresh('timetable', { semester });
  }, [semester]);

  const items = useMemo(
    () => paletteItems({ links, timetableSettings, timetable, todos, memos }),
    [links, timetableSettings, timetable, todos, memos],
  );
  const results = useMemo(() => searchPalette(items, query), [items, query]);
  const current = Math.min(active, results.length - 1);
  const optionId = (index: number) => `${listId}-${index}`;

  useLayoutEffect(() => {
    if (current >= 0) listRef.current?.children[current]?.scrollIntoView({ block: 'nearest' });
  }, [current]);

  function choose(index: number) {
    const item = results[index];
    if (item === undefined) return;
    // Closed first, so the focus it returns does not scroll away from a jumped-to item.
    onClose();
    run(item.action);
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.nativeEvent.isComposing) return;
    const next = moveActive(event.key, current, results.length);
    if (next !== null) {
      event.preventDefault();
      setActive(next);
    } else if (event.key === 'Enter') {
      event.preventDefault();
      choose(current);
    }
  }

  return (
    <Modal className="palette" label="빠른 검색" onClose={onClose}>
      <div className="palette-panel">
        <input
          className="palette-input"
          type="text"
          role="combobox"
          aria-label="링크, 강의실, 할 일, 메모, 화면 검색"
          aria-expanded={results.length > 0}
          aria-controls={listId}
          aria-autocomplete="list"
          aria-activedescendant={current >= 0 ? optionId(current) : undefined}
          placeholder="링크, 강의실, 할 일, 메모, 화면 검색"
          autoComplete="off"
          spellCheck={false}
          value={query}
          onChange={(event) => {
            setQuery(event.target.value);
            setActive(0);
          }}
          onKeyDown={onKeyDown}
        />
        <div ref={listRef} id={listId} className="palette-list" role="listbox" aria-label="검색 결과">
          {results.map((item, index) => (
            // biome-ignore lint/a11y/useKeyWithClickEvents: the combobox input drives the options from the keyboard
            <div
              key={item.key}
              id={optionId(index)}
              role="option"
              tabIndex={-1}
              aria-selected={index === current}
              // Keep focus in the input.
              onMouseDown={(event) => event.preventDefault()}
              className="palette-option"
              onMouseMove={() => { if (index !== current) setActive(index); }}
              onClick={() => choose(index)}
            >
              <span className="palette-kind" data-kind={item.kind}>{KIND_LABELS[item.kind]}</span>
              <span className="palette-text">
                <span className="palette-title">{item.title}</span>
                {item.detail !== '' && <span className="palette-detail">{item.detail}</span>}
              </span>
            </div>
          ))}
        </div>
        {results.length === 0 && <p className="palette-empty" role="status">‘{query.trim()}’와 맞는 항목이 없습니다.</p>}
        <p className="palette-hint" aria-hidden="true">
          <span><kbd>↑</kbd><kbd>↓</kbd> 이동</span>
          <span><kbd>Enter</kbd> 열기</span>
          <span><kbd>Esc</kbd> 닫기</span>
          <span><kbd>?</kbd> 단축키</span>
        </p>
      </div>
    </Modal>
  );
}

function HelpDialog({ onClose }: { onClose: () => void }) {
  const titleId = useId();
  return (
    <Modal className="palette-help" label="단축키" onClose={onClose}>
      <div className="palette-panel">
        <div className="palette-help-head">
          <h2 id={titleId}>단축키</h2>
          {/* biome-ignore lint/a11y/noAutofocus: the dialog's only control; Enter or Esc closes it */}
          <button type="button" className="palette-help-close" aria-label="닫기" autoFocus onClick={onClose}>×</button>
        </div>
        <table className="palette-help-table" aria-labelledby={titleId}>
          <tbody>
            {SHORTCUTS.map((shortcut) => (
              <tr key={shortcut.action}>
                <th scope="row">
                  {shortcut.keys.map((key) => <kbd key={key}>{key}</kbd>)}
                </th>
                <td>{shortcut.action}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <p className="palette-hint">입력 칸에 글을 쓰는 중에는 단축키가 동작하지 않습니다.</p>
      </div>
    </Modal>
  );
}
