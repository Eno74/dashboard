import { type CSSProperties, useEffect, useRef, useState } from 'react';
import { searchUrl } from '../lib/search.ts';
import { DASHBOARD_HASH } from '../lib/route.ts';
import { preparePortal, returnThroughSearch } from '../lib/portalTransition.ts';

/** Sends the query directly to Google without storing search history. */
export function SearchBox({ focusOnMount = false }: { focusOnMount?: boolean }) {
  const [text, setText] = useState('');
  const form = useRef<HTMLFormElement>(null);
  const [expansion, setExpansion] = useState<CSSProperties | null>(null);
  const returnController = useRef<AbortController | null>(null);
  const [returning, setReturning] = useState(false);
  useEffect(() => () => returnController.current?.abort(), []);

  function openDashboard() {
    if (returning) return;
    // The double-click selects text and focuses the bar; neither highlight
    // should travel with the transition.
    window.getSelection()?.removeAllRanges();
    if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
    if (location.hash === DASHBOARD_HASH) {
      if (!form.current || document.querySelector('.portal-widgets')) return;
      const controller = new AbortController();
      returnController.current = controller;
      setReturning(true);
      void returnThroughSearch(form.current, controller.signal).finally(() => {
        if (!controller.signal.aborted) setReturning(false);
      });
      return;
    }
    if (expansion !== null) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) {
      location.hash = DASHBOARD_HASH;
      return;
    }
    const rect = form.current?.getBoundingClientRect();
    if (!rect) return;
    preparePortal(rect);
    setExpansion({
      left: rect.left, top: rect.top, width: rect.width, height: rect.height,
    });
  }

  return (
    <>
    <form
      ref={form}
      onAnimationEnd={(event) => {
        if (event.target === event.currentTarget && expansion !== null) location.hash = DASHBOARD_HASH;
      }}
      className="search"
      onSubmit={(event) => {
        event.preventDefault();
        if (expansion !== null || returning) return;
        const query = text.trim();
        if (query === '') return;
        location.assign(searchUrl(query));
      }}
    >
      <input
        // biome-ignore lint/a11y/noAutofocus: the start page is a keyboard-driven new tab
        autoFocus={focusOnMount}
        type="search"
        name="q"
        value={text}
        onChange={(event) => setText(event.target.value)}
        placeholder="Google에서 검색"
        aria-label="검색"
        autoComplete="off"
        title="더블클릭 또는 Alt+Enter로 대시보드 열기"
        onDoubleClick={openDashboard}
        onKeyDown={(event) => {
          if (event.altKey && event.key === 'Enter') {
            event.preventDefault();
            openDashboard();
          }
        }}
      />
      <button type="submit" aria-label="Google 검색">↗</button>
    </form>
    {expansion !== null && (
      <div
        className="search-expansion"
        style={expansion}
        aria-hidden="true"
      />
    )}
    </>
  );
}
