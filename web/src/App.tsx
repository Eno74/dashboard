import { useEffect } from 'react';
import { Dashboard } from './dashboard/Dashboard.tsx';
import { HackathonsPage } from './hackathons/HackathonsPage.tsx';
import { type Route, useRoute } from './lib/route.ts';
import { MailPage } from './mail/MailPage.tsx';
import { StartScreen } from './start/StartScreen.tsx';
import { StocksPage } from './stocks/StocksPage.tsx';

const TITLES = { start: '시작화면', dashboard: '대시보드', stocks: '주식', hackathons: '공모전', mail: '메일' } as const;

function view(route: Route) {
  switch (route) {
    case 'dashboard': return <Dashboard />;
    case 'stocks': return <StocksPage />;
    case 'hackathons': return <HackathonsPage />;
    case 'mail': return <MailPage />;
    default: return <StartScreen />;
  }
}

/** One page, five views; only the visible view is mounted, so hidden ones run no animation or timers. */
export default function App() {
  const route = useRoute();

  useEffect(() => {
    document.title = TITLES[route];
  }, [route]);

  const dived = route === 'stocks' || route === 'hackathons' || route === 'mail';
  return (
    <>
      {/* Pages opened from a widget lie below the dashboard: the same sky, pushed further in and darker. */}
      <div
        className={`app-space ${route !== 'start' ? 'app-space-deep' : ''} ${dived ? 'app-space-dive' : ''}`}
        aria-hidden="true"
      />
      {view(route)}
    </>
  );
}
