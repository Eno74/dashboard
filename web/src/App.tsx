import { useEffect, useRef } from 'react';
import { Dashboard } from './dashboard/Dashboard.tsx';
import { HackathonsPage } from './hackathons/HackathonsPage.tsx';
import { CommandPalette } from './palette/CommandPalette.tsx';
import { type Route, useRoute } from './lib/route.ts';
import { useSpaceSky } from './space/useSpaceSky.ts';
import { MailPage } from './mail/MailPage.tsx';
import { QuotaPage } from './quota/QuotaPage.tsx';
import { ServerStatusPage } from './serverstatus/ServerStatusPage.tsx';
import { StartScreen } from './start/StartScreen.tsx';
import { StocksRedirect } from './stockslink/StocksRedirect.tsx';
import { ThemePage } from './theme/ThemePage.tsx';

const TITLES = {
  start: '시작화면',
  dashboard: '대시보드',
  stocks: '주식',
  hackathons: '공모전',
  mail: '메일',
  server: '서버 상태',
  quota: '사용 한도',
  theme: '테마',
} as const;

function view(route: Route) {
  switch (route) {
    case 'dashboard': return <Dashboard />;
    case 'stocks': return <StocksRedirect />;
    case 'hackathons': return <HackathonsPage />;
    case 'mail': return <MailPage />;
    case 'server': return <ServerStatusPage />;
    case 'quota': return <QuotaPage />;
    case 'theme': return <ThemePage />;
    default: return <StartScreen />;
  }
}

/** Only the visible view is mounted, so hidden ones run no animation or timers. */
export default function App() {
  const route = useRoute();
  const nebula = useRef<HTMLCanvasElement>(null);
  const stars = useRef<HTMLCanvasElement>(null);
  useSpaceSky(nebula, stars);

  useEffect(() => {
    document.title = TITLES[route];
  }, [route]);

  const dived = route !== 'start' && route !== 'dashboard';
  return (
    <>
      {/* Pages opened from a widget lie below the dashboard: the same sky, pushed further in and darker.
          The nebula is further away than the stars and moves less with the camera. */}
      <div
        className={`app-space ${route !== 'start' ? 'app-space-deep' : ''} ${dived ? 'app-space-dive' : ''}`}
        aria-hidden="true"
      >
        <div className="app-space-far">
          <canvas ref={nebula} className="app-space-nebula" />
        </div>
        <canvas ref={stars} className="app-space-stars" />
      </div>
      {view(route)}
      <CommandPalette />
    </>
  );
}
