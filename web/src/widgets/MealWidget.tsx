import { useEffect, useState } from 'react';
import { isDorm } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import type { Dorm, DormMenuDay } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated, RefreshButton } from './CacheStatus.tsx';
import type { WidgetProps } from './types.ts';

const DORMS: readonly { dorm: Dorm; label: string }[] = [
  { dorm: 'kb', label: 'KB' },
  { dorm: 'sunglim', label: '성림' },
  { dorm: 'surim', label: '수림' },
];

const WEEKDAYS = ['월', '화', '수', '목', '금', '토', '일'];

type Meal = 'breakfast' | 'lunch' | 'dinner';

const MEALS: readonly { key: Meal; label: string }[] = [
  { key: 'breakfast', label: '아침' },
  { key: 'lunch', label: '점심' },
  { key: 'dinner', label: '저녁' },
];

function localDate(now: Date): string {
  const month = String(now.getMonth() + 1).padStart(2, '0');
  const day = String(now.getDate()).padStart(2, '0');
  return `${now.getFullYear()}-${month}-${day}`;
}

function currentMeal(now: Date): Meal {
  const minutes = now.getHours() * 60 + now.getMinutes();
  if (minutes < 10 * 60) return 'breakfast';
  if (minutes < 14 * 60 + 30) return 'lunch';
  return 'dinner';
}

function dayNumber(day: DormMenuDay): string {
  return String(Number(day.date.slice(8, 10)));
}

/** Weekly dormitory menu of one housing restaurant, one day at a time. */
export function MealWidget({ instance, onConfigChange }: WidgetProps) {
  const dorm: Dorm = isDorm(instance.config.dorm) ? instance.config.dorm : 'kb';
  const cached = useCached(caches.meals);
  // The cache holds one dormitory; never show another one's menu.
  const menu = cached.data?.dorm === dorm ? cached.data : null;
  const [picked, setPicked] = useState<string | null>(null);

  useEffect(() => {
    void requestRefresh('meals', { dorm });
  }, [dorm]);

  const now = new Date();
  const today = localDate(now);
  const days = menu?.days ?? [];
  const selected =
    days.find((day) => day.date === picked) ?? days.find((day) => day.date === today) ?? days[0] ?? null;

  function chooseDorm(next: Dorm) {
    if (next === dorm) return;
    setPicked(null);
    onConfigChange({ ...instance.config, dorm: next });
    void requestRefresh('meals', { dorm: next });
  }

  return (
    <div className="meal-widget">
      <fieldset className="meal-dorms">
        <legend className="sr-only">생활관</legend>
        {DORMS.map((item) => (
          <button
            key={item.dorm}
            type="button"
            className="meal-dorm"
            aria-pressed={item.dorm === dorm}
            onClick={() => chooseDorm(item.dorm)}
          >
            {item.label}
          </button>
        ))}
      </fieldset>
      {menu !== null && <p className="meal-week">{menu.week}</p>}
      {menu === null ? (
        <p>이 생활관의 식단을 아직 가져오지 못했습니다.</p>
      ) : (
        <>
          <fieldset className="meal-days">
            <legend className="sr-only">요일</legend>
            {days.map((day, index) => (
              <button
                key={day.date}
                type="button"
                className={`meal-day${day.date === today ? ' is-today' : ''}`}
                aria-pressed={day.date === selected?.date}
                aria-label={`${WEEKDAYS[index] ?? ''}요일 ${dayNumber(day)}일`}
                onClick={() => setPicked(day.date)}
              >
                <span>{WEEKDAYS[index]}</span>
                <span className="meal-day-number">{dayNumber(day)}</span>
              </button>
            ))}
          </fieldset>
          {selected !== null && (
            <div className="meal-sections">
              {MEALS.map(({ key, label }) => {
                const items = selected[key];
                const current = selected.date === today && currentMeal(now) === key;
                return (
                  <section key={key} className={`meal-section${current ? ' is-current' : ''}`}>
                    <h3>{label}</h3>
                    {items.length === 0 ? (
                      <p className="meal-empty">없음</p>
                    ) : (
                      <ul className="meal-items">
                        {items.map((item, index) => (
                          // biome-ignore lint/suspicious/noArrayIndexKey: a menu may repeat an item
                          <li key={`${index}-${item}`}>{item}</li>
                        ))}
                      </ul>
                    )}
                  </section>
                );
              })}
            </div>
          )}
        </>
      )}
      <CacheStatus cached={cached} label="식단" />
      <div className="actions">
        <RefreshButton onRefresh={() => requestRefresh('meals', { dorm })} />
        <LastUpdated cached={cached} />
      </div>
    </div>
  );
}
