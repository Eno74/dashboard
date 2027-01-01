import { type MouseEvent, type ReactNode, useEffect, useLayoutEffect, useRef } from 'react';
import { surfaceToDashboard, useDiveArrival } from '../space/portalTransition.ts';
import { DASHBOARD_HASH, holdRoute } from '../lib/route.ts';
import { ServerBanner } from './ServerBanner.tsx';

/** Blocks the dive transition flies in and out: every card on the page. */
const PANELS = '.card';

interface Props {
  /** Page class next to `page` (colour tokens, page-only rules). */
  className: string;
  /** Bar content before the back button. A focused view supplies its own way back instead. */
  bar: ReactNode;
  children: ReactNode;
}

/**
 * Page opened by diving into a dashboard widget (contests, mail): the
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

  // Every way back to the dashboard (the button, the browser's back button) plays the exit
  // while this page stays on screen; any other change shows the next view at once.
  useEffect(() => {
    const page = location.hash;
    const stop = holdRoute((to) => {
      leaving.current?.abort();
      leaving.current = null;
      if (to !== DASHBOARD_HASH || !root.current) return null;
      const controller = new AbortController();
      leaving.current = controller;
      return surfaceToDashboard(root.current, PANELS, controller.signal, page);
    });
    return () => {
      stop();
      leaving.current?.abort();
    };
  }, []);

  function back() {
    if (!leaving.current) location.hash = DASHBOARD_HASH;
  }

  function onBarDoubleClick(event: MouseEvent<HTMLElement>) {
    if (event.target instanceof Element && event.target.closest('button, a, input, select, textarea, label')) return;
    back();
  }

  return (
    <main className={`page ${className}`} ref={root}>
      {bar !== null && (
        <>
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
          <ServerBanner />
        </>
      )}
      {children}
    </main>
  );
}
