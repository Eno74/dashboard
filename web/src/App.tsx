import { useEffect } from 'react';
import { Dashboard } from './dashboard/Dashboard.tsx';
import { useRoute } from './lib/route.ts';
import { StartScreen } from './start/StartScreen.tsx';
import { StocksPage } from './stocks/StocksPage.tsx';

const TITLES = { start: '시작화면', dashboard: '대시보드', stocks: '주식' } as const;

/** One page, three views; only the visible view is mounted, so hidden ones run no animation or timers. */
export default function App() {
  const route = useRoute();

  useEffect(() => {
    document.title = TITLES[route];
  }, [route]);

  return (
    <>
      {/* The stocks page shares the dashboard's sky, so moving between them does not jump. */}
      <div className={`app-space ${route !== 'start' ? 'app-space-deep' : ''}`} aria-hidden="true" />
      {route === 'dashboard' ? <Dashboard /> : route === 'stocks' ? <StocksPage /> : <StartScreen />}
    </>
  );
}
