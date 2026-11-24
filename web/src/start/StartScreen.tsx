import { LinkList } from '../widgets/LinkList.tsx';
import { Clock } from './Clock.tsx';
import { SearchBox } from './SearchBox.tsx';
import { WeatherPanel } from './WeatherPanel.tsx';
import { useStartReturn } from '../space/portalTransition.ts';

// Start screen. Everything here renders without the server: the clock and the
// search box are local, the weather and links come from the last cached copy in
// this browser. The search box expands into the dashboard on double-click.
export function StartScreen() {
  useStartReturn();
  return (
    <main className="start">
      <aside className="start-weather">
        <WeatherPanel />
      </aside>
      <section className="start-content" aria-label="시작화면">
        <Clock />
        <SearchBox focusOnMount />
        <LinkList />
      </section>
    </main>
  );
}
