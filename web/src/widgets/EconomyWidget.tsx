import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { caches } from '../lib/cache.ts';
import { economyNamesOf, formatEconomyPeriod, formatEconomyValue } from '../lib/markets.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import type { WidgetProps } from './types.ts';

/** Picked Bank of Korea ECOS key statistics (rates, exchange rates, prices). */
export function EconomyWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const cached = useCached(caches.economy);
  const [editing, setEditing] = useState(false);

  useEffect(() => {
    const stop = trackRefreshTarget('economy', {});
    void requestRefresh('economy');
    return stop;
  }, []);

  const indicators = cached.data ?? [];
  const names = economyNamesOf(instance.config, indicators);

  function toggle(name: string) {
    const next = names.includes(name) ? names.filter((n) => n !== name) : [...names, name];
    onConfigChange({ ...instance.config, names: next });
  }

  const editButton = (
    <button type="button" className="pill pill-quiet" disabled={cached.data === null} onClick={() => setEditing(!editing)}>
      {editing ? '닫기' : '편집'}
    </button>
  );

  const categories = [...new Set(indicators.map((i) => i.category))];

  return (
    <div className="economy-widget">
      {headerActionsTarget ? createPortal(editButton, headerActionsTarget) : editButton}
      <CacheStatus cached={cached} label="경제 지표" />
      {cached.data === null && cached.error === null && <CardState kind="empty">아직 자료를 가져오지 않았습니다.</CardState>}
      {editing ? (
        <div className="economy-widget-picker">
          {categories.map((category) => (
            <fieldset key={category}>
              <legend>{category || '기타'}</legend>
              {indicators.filter((i) => i.category === category).map((i) => (
                <label key={i.name}>
                  <input type="checkbox" checked={names.includes(i.name)} onChange={() => toggle(i.name)} /> {i.name}
                </label>
              ))}
            </fieldset>
          ))}
        </div>
      ) : (
        cached.data !== null && (
          names.length === 0 ? (
            <CardState kind="empty">고른 지표가 없습니다. 편집에서 지표를 고르세요.</CardState>
          ) : (
            <ul className="economy-widget-list">
              {names.map((name) => {
                const indicator = indicators.find((i) => i.name === name);
                return (
                  <li key={name} className="economy-widget-row">
                    <span className="economy-widget-name" title={name}>{name}</span>
                    <span>{indicator ? formatEconomyValue(indicator) : '—'}</span>
                    <span className="economy-widget-period">{indicator ? formatEconomyPeriod(indicator.period) : '목록에 없음'}</span>
                  </li>
                );
              })}
            </ul>
          )
        )
      )}
    </div>
  );
}
