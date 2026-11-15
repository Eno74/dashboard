import { useEffect, useState } from 'react';
import { greeting } from './greeting.ts';

/** Local-time clock from the system clock, to the minute. Ticks only while the page is visible. */
export function Clock() {
  const [now, setNow] = useState(() => new Date());

  useEffect(() => {
    let timer: number | undefined;
    const tick = () => {
      const current = new Date();
      setNow(current);
      // Wake just after the next minute starts.
      const untilNextMinute = 60_000 - (current.getSeconds() * 1000 + current.getMilliseconds());
      timer = window.setTimeout(tick, untilNextMinute + 50);
    };
    const onVisibility = () => {
      window.clearTimeout(timer);
      if (!document.hidden) tick();
    };
    tick();
    document.addEventListener('visibilitychange', onVisibility);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, []);

  return (
    <>
    <time className="clock" dateTime={now.toISOString()}>
      <span className="clock-time">
        {now.toLocaleTimeString('ko-KR', { hour: '2-digit', minute: '2-digit', hour12: false })}
      </span>
      <span className="clock-date">
        {now.toLocaleDateString('ko-KR', { month: 'long', day: 'numeric', weekday: 'long' })}
      </span>
    </time>
      <p className="start-greeting">{greeting(now.getHours())}</p>
    </>
  );
}
