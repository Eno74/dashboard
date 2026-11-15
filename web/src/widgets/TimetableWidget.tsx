import { useEffect, useState } from 'react';
import { isSemester } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import type { TimetableEntry } from '../lib/model.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated, RefreshButton } from './CacheStatus.tsx';
import type { WidgetProps } from './types.ts';

const TERMS = [
  { value: '1', label: '1학기' },
  { value: '2', label: '2학기' },
  { value: 'summer', label: '여름학기' },
  { value: 'winter', label: '겨울학기' },
] as const;

const DAY_NAMES = ['', '월', '화', '수', '목', '금', '토', '일'];

function semesterLabel(semester: string): string {
  const [year, term] = semester.split('-');
  return `${year}년 ${TERMS.find((candidate) => candidate.value === term)?.label ?? term}`;
}

function byDay(entries: readonly TimetableEntry[]): [number, TimetableEntry[]][] {
  const days = new Map<number, TimetableEntry[]>();
  for (const entry of entries) {
    days.set(entry.day, [...(days.get(entry.day) ?? []), entry]);
  }
  return [...days.entries()]
    .sort(([a], [b]) => a - b)
    .map(([day, list]): [number, TimetableEntry[]] => [day, [...list].sort((a, b) => a.start.localeCompare(b.start))]);
}

/**
 * Weekly timetable of the semester stored in this widget's config. The server
 * only returns what was saved earlier: this page cannot import from FOR-S (it
 * has no school login), so a semester without saved entries is reported as
 * empty, never filled in.
 */
export function TimetableWidget({ instance, onConfigChange }: WidgetProps) {
  const configured = typeof instance.config.semester === 'string' ? instance.config.semester : null;
  const semester = configured !== null && isSemester(configured) ? configured : null;
  const cached = useCached(caches.timetable);

  useEffect(() => {
    if (semester !== null) void requestRefresh('timetable', { semester });
  }, [semester]);

  return (
    <div className="timetable-widget">
      <SemesterForm
        semester={semester}
        onApply={(next) => onConfigChange({ ...instance.config, semester: next })}
      />
      {semester === null && <p>표시할 학기를 선택하세요.</p>}
      {semester !== null && (
        <>
          <CacheStatus cached={cached} label="시간표" />
          <Entries semester={semester} data={cached.data} hasError={cached.error !== null} />
          <div className="actions">
            <RefreshButton onRefresh={() => requestRefresh('timetable', { semester })} />
            <LastUpdated cached={cached} />
          </div>
        </>
      )}
    </div>
  );
}

function Entries({
  semester,
  data,
  hasError,
}: {
  semester: string;
  data: { semester: string; entries: TimetableEntry[] } | null;
  hasError: boolean;
}) {
  // The cache holds one semester; another semester's entries are never shown as this one's.
  if (data === null || data.semester !== semester) {
    return <p>{hasError ? '이 학기의 시간표를 아직 가져오지 못했습니다.' : '이 학기의 시간표를 아직 가져오지 않았습니다.'}</p>;
  }
  if (data.entries.length === 0) {
    return (
      <p>
        {semesterLabel(semester)}에 서버에 저장된 시간표가 없습니다. 이 페이지에서는 FOR-S 시간표를 가져올 수 없습니다.
      </p>
    );
  }
  return (
    <div className="timetable-days">
      {byDay(data.entries).map(([day, entries]) => (
        <section key={day} aria-label={`${DAY_NAMES[day]}요일`}>
          <h3>{DAY_NAMES[day]}</h3>
          <ul>
            {entries.map((entry, index) => (
              // biome-ignore lint/suspicious/noArrayIndexKey: entries have no id; the list is replaced as a whole
              <li key={`${index}:${entry.course}:${entry.start}`}>
                <span className="event-time">
                  {entry.start}–{entry.end}
                </span>{' '}
                {entry.course}
                {(entry.room !== '' || entry.professor !== '') && (
                  <span className="event-location">
                    {' '}
                    · {[entry.room, entry.professor].filter((part) => part !== '').join(' · ')}
                  </span>
                )}
              </li>
            ))}
          </ul>
        </section>
      ))}
    </div>
  );
}

function SemesterForm({ semester, onApply }: { semester: string | null; onApply: (semester: string) => void }) {
  const [initialYear, initialTerm] = semester?.split('-') ?? [String(new Date().getFullYear()), '1'];
  const [year, setYear] = useState(initialYear ?? '');
  const [term, setTerm] = useState(initialTerm ?? '1');
  const candidate = `${year}-${term}`;
  const valid = isSemester(candidate);

  return (
    <form
      className="semester-form"
      onSubmit={(event) => {
        event.preventDefault();
        if (valid) onApply(candidate);
      }}
    >
      <input
        aria-label="학년도"
        type="number"
        min={2000}
        max={2999}
        value={year}
        onChange={(event) => setYear(event.target.value)}
      />
      <select aria-label="학기" value={term} onChange={(event) => setTerm(event.target.value)}>
        {TERMS.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
      <button type="submit" disabled={!valid || candidate === semester}>
        학기 적용
      </button>
    </form>
  );
}
