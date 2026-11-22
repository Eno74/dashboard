import { type MouseEvent, type ReactNode, useEffect, useLayoutEffect, useRef } from 'react';
import { surfaceToDashboard, useDiveArrival } from '../lib/portalTransition.ts';

/** Blocks the dive transition flies in and out: every card on the page. */
const PANELS = '.card';

interface Props {
  /** Page class next to `page` (colour tokens, page-only rules). */
  className: string;
  /** Bar content before the back button. */
  bar: ReactNode;
  children: ReactNode;
}

/**
 * Page opened by diving into a dashboard widget (stocks, contests, mail): the
 * page shell, the top bar with the way back, and the dive transitions.
 */
export function DivePage({ className, bar, children }: Props) {
  const root = useRef<HTMLElement>(null);

  // The window keeps the dashboard's scroll across the route change; open at the top
  // before the arrival measures the cards.
  useLayoutEffect(() => {
    window.scrollTo(0, 0);
  }, []);
  useDiveArrival(root, PANELS);
  const leaving = useRef<AbortController | null>(null);
  useEffect(() => () => leaving.current?.abort(), []);

  function back() {
    if (leaving.current || !root.current) return;
    const controller = new AbortController();
    leaving.current = controller;
    void surfaceToDashboard(root.current, PANELS, controller.signal).finally(() => {
      if (leaving.current === controller) leaving.current = null;
    });
  }

  function onBarDoubleClick(event: MouseEvent<HTMLElement>) {
    if (event.target instanceof Element && event.target.closest('button, a, input, select, textarea, label')) return;
    back();
  }

  return (
    <main className={`page ${className}`} ref={root}>
      {/* biome-ignore lint/a11y/noStaticElementInteractions: double-click is a mouse shortcut for the back button */}
      <header className="card page-bar" onDoubleClick={onBarDoubleClick}>
        {bar}
        <button
          type="button"
          className="pill pill-quiet page-bar-exit"
          aria-label="대시보드로 돌아가기"
          title="대시보드로 돌아가기"
          onClick={back}
        >
          <svg
            aria-hidden="true"
            width="20"
            height="20"
            viewBox="0 0 24 24"
            fill="none"
            stroke="currentColor"
            strokeWidth="2.5"
            strokeLinecap="round"
            strokeLinejoin="round"
          >
            <path d="m21 3-7 7m0-7v7h7M3 21l7-7m-7 0h7v7" />
          </svg>
        </button>
      </header>
      {children}
    </main>
  );
}
