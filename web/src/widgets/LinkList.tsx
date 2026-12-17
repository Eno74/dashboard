import { type PointerEvent, useEffect, useRef, useState } from 'react';
import { putLinks } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { isWebUrl, moveItem } from '../lib/links.ts';
import type { Link } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { usePointerDrag } from '../lib/usePointerDrag.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { LinkIcon } from './LinkIcon.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';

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
  const listRef = useRef<HTMLUListElement>(null);

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  const all = pending ?? cached.data ?? [];
  // Only links marked for the start screen; indices stay those of the full list,
  // which is what is saved. A list cached before the flag existed has no home: show it.
  const links = all
    .map((link, index) => ({ link, index }))
    .filter(({ link }) => link.home !== false && isWebUrl(link.url));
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

  const pointer = usePointerDrag<{ from: number; over: number }>({
    threshold: 6,
    axis: 'distance',
    capture: 'threshold',
    onMove: (press, event) => press.moved
      ? { ...press.data, over: nearest(event.clientX, event.clientY) }
      : press.data,
    onEnd: (press) => {
      if (press.moved && press.data.over !== press.data.from) void reorder(press.data.from, press.data.over);
    },
  });
  const drag = pointer.drag;

  function onPointerDown(event: PointerEvent<HTMLLIElement>, index: number) {
    if (saving) return;
    pointer.start(event, () => ({ from: index, over: index }));
  }

  return (
    <nav className="links" aria-label="링크">
      {links.length > 0 && (
        <ul ref={listRef}>
          {links.map(({ link, index }) => {
            const classes = [];
            if (drag?.moved && index === drag.data.from) classes.push('is-dragging');
            if (drag?.moved && index === drag.data.over && index !== drag.data.from) {
              classes.push(drag.data.over < drag.data.from ? 'drop-before' : 'drop-after');
            }
            return (
              <li
                key={`${index}:${link.url}`}
                className={classes.join(' ') || undefined}
                // The dragged icon follows the pointer; others keep their place until the drop.
                style={
                  drag?.moved && index === drag.data.from
                    ? { transform: `translate(${drag.dx}px, ${drag.dy}px)` }
                    : undefined
                }
                onPointerDown={(event) => onPointerDown(event, index)}
              >
                <a
                  href={link.url}
                  rel="noreferrer"
                  draggable={false}
                  onClick={(event) => {
                    if (!pointer.consumeClick(event)) return;
                    event.preventDefault();
                  }}
                >
                  <LinkIcon key={`${link.url} ${link.icon ?? ''}`} url={link.url} title={link.title} icon={link.icon} />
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
