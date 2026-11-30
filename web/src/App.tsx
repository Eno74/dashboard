import { useEffect, useRef } from 'react';
import { Dashboard } from './dashboard/Dashboard.tsx';
import { HackathonsPage } from './hackathons/HackathonsPage.tsx';
import { LayoutPage } from './layout/LayoutPage.tsx';
import { type Route, useRoute } from './lib/route.ts';
import { useSpaceSky } from './space/useSpaceSky.ts';
import { MailPage } from './mail/MailPage.tsx';
import { StartScreen } from './start/StartScreen.tsx';
import { StocksPage } from './stocks/StocksPage.tsx';
import { useStocksHandoff } from './stockslink/useStocksHandoff.ts';

const TITLES = {
  start: '시작화면',
  dashboard: '대시보드',
  stocks: '주식',
  hackathons: '공모전',
  mail: '메일',
  layout: '배치 미리보기',
} as const;

/** This dashboard's own stocks page, unless the stocks service took over and the address moves there. */
function StocksView() {
  return useStocksHandoff() ? null : <StocksPage />;
}

function view(route: Route) {
  switch (route) {
    case 'dashboard': return <Dashboard />;
    case 'stocks': return <StocksView />;
    case 'hackathons': return <HackathonsPage />;
    case 'mail': return <MailPage />;
    case 'layout': return <LayoutPage />;
    default: return <StartScreen />;
  }
}

/** One page, six views; only the visible view is mounted, so hidden ones run no animation or timers. */
export default function App() {
  const route = useRoute();
  const nebula = useRef<HTMLCanvasElement>(null);
  const stars = useRef<HTMLCanvasElement>(null);
  useSpaceSky(nebula, stars);

  useEffect(() => {
    document.title = TITLES[route];
  }, [route]);

  const dived = route === 'stocks' || route === 'hackathons' || route === 'mail';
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
    </>
  );
}
