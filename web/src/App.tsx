import { useEffect } from 'react';
import { Dashboard } from './dashboard/Dashboard.tsx';
import { useRoute } from './lib/route.ts';
import { StartScreen } from './start/StartScreen.tsx';

const TITLES = { start: '시작화면', dashboard: '대시보드' } as const;

/** One page, two views; only the visible view is mounted, so the hidden one runs no animation or timers. */
export default function App() {
  const route = useRoute();

  useEffect(() => {
    document.title = TITLES[route];
  }, [route]);

  return (
    <>
      <div className={`app-space ${route === 'dashboard' ? 'app-space-deep' : ''}`} aria-hidden="true" />
      {route === 'dashboard' ? <Dashboard /> : <StartScreen />}
    </>
  );
}
