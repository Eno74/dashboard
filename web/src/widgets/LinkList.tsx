import { type PointerEvent, useEffect, useRef, useState } from 'react';
import { putLinks } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { isWebUrl, moveItem } from '../lib/links.ts';
import type { Link } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { LinkIcon } from './LinkIcon.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';

/** Pointer travel (px) before a press on an icon becomes a drag instead of a click. */
const DRAG_THRESHOLD = 6;

interface Drag {
  pointerId: number;
  from: number;
  over: number;
  startX: number;
  startY: number;
  dx: number;
  dy: number;
  moved: boolean;
}

/**
 * Start-screen links. Shows the last cached list immediately; the refresh
 * request runs after the first render and a failure only adds an error line.
 * Dragging an icon reorders the shared list on the server (the dashboard links
 * widget shows the same order); the order on screen only sticks once the PUT succeeded.
 */
export function LinkList() {
  const cached = useCached(caches.links);
  const [pending, setPending] = useState<Link[] | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [drag, setDrag] = useState<Drag | null>(null);
  const listRef = useRef<HTMLUListElement>(null);
  // A drag ends with a click on the link; this swallows it so the drop never navigates.
  const suppressClick = useRef(false);

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  const all = pending ?? cached.data ?? [];
  // Indices stay those of the full list, which is what is saved.
  const links = all.map((link, index) => ({ link, index })).filter(({ link }) => isWebUrl(link.url));
  const saving = state.kind === 'saving';

  async function reorder(from: number, to: number) {
    const next = moveItem(all, from, to);
    setPending(next);
    setState({ kind: 'saving' });
    try {
      await putLinks(next);
    } catch (err) {
      setPending(null);
      setState({ kind: 'failed', message: errorMessage(err) });
      return;
    }
    const refreshed = await requestRefresh('links');
    if (refreshed) setPending(null);
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
  }

  /** Full-list index of the icon nearest to the pointer. */
  function nearest(x: number, y: number): number {
    const items = Array.from(listRef.current?.children ?? []);
    let best = 0;
    let bestDistance = Number.POSITIVE_INFINITY;
    items.forEach((item, position) => {
      const rect = item.getBoundingClientRect();
      const distance = Math.hypot(rect.left + rect.width / 2 - x, rect.top + rect.height / 2 - y);
      if (distance < bestDistance) {
        bestDistance = distance;
        best = position;
      }
    });
    return links[best]?.index ?? 0;
  }

  function onPointerDown(event: PointerEvent<HTMLLIElement>, index: number) {
    if (saving || event.button !== 0) return;
    setDrag({
      pointerId: event.pointerId,
      from: index,
      over: index,
      startX: event.clientX,
      startY: event.clientY,
      dx: 0,
      dy: 0,
      moved: false,
    });
  }

  function onPointerMove(event: PointerEvent<HTMLLIElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    const dx = event.clientX - drag.startX;
    const dy = event.clientY - drag.startY;
    const moved = drag.moved || Math.hypot(dx, dy) > DRAG_THRESHOLD;
    if (!moved) return;
    // Capture only once it is a drag: capturing on press retargets the click to
    // the list item, so a plain click would never follow the link.
    if (!drag.moved) event.currentTarget.setPointerCapture(event.pointerId);
    setDrag({ ...drag, dx, dy, moved, over: nearest(event.clientX, event.clientY) });
  }

  function onPointerUp(event: PointerEvent<HTMLLIElement>) {
    if (drag === null || drag.pointerId !== event.pointerId) return;
    setDrag(null);
    if (!drag.moved) return;
    suppressClick.current = true;
    if (drag.over !== drag.from) void reorder(drag.from, drag.over);
  }

  return (
    <nav className="links" aria-label="링크">
      {links.length > 0 && (
        <ul ref={listRef}>
          {links.map(({ link, index }) => {
            const classes = [];
            if (drag?.moved && index === drag.from) classes.push('is-dragging');
            if (drag?.moved && index === drag.over && index !== drag.from) {
              classes.push(drag.over < drag.from ? 'drop-before' : 'drop-after');
            }
            return (
              <li
                key={`${index}:${link.url}`}
                className={classes.join(' ') || undefined}
                // The dragged icon follows the pointer; others keep their place until the drop.
                style={
                  drag?.moved && index === drag.from
                    ? { transform: `translate(${drag.dx}px, ${drag.dy}px)` }
                    : undefined
                }
                onPointerDown={(event) => onPointerDown(event, index)}
                onPointerMove={onPointerMove}
                onPointerUp={onPointerUp}
                onPointerCancel={() => setDrag(null)}
              >
                <a
                  href={link.url}
                  rel="noopener noreferrer"
                  draggable={false}
                  onClick={(event) => {
                    if (!suppressClick.current) return;
                    suppressClick.current = false;
                    event.preventDefault();
                  }}
                >
                  <LinkIcon key={link.url} url={link.url} title={link.title} />
                  <span className="link-title">{link.title}</span>
                </a>
              </li>
            );
          })}
        </ul>
      )}
      <CacheStatus cached={cached} />
      {saving && <Toast>링크 순서를 서버에 저장하는 중입니다…</Toast>}
      <SaveMessage state={state} />
    </nav>
  );
}
