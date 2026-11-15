import { useEffect, useRef, useState } from 'react';
import { getTimetableSemesters } from '../lib/api.ts';

/** Only lists saved semesters; selecting one changes the widget, never the server data. */
export function SavedTimetablePicker({ onSelect }: { onSelect: (semester: string) => void }) {
  const [semesters, setSemesters] = useState<string[] | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  async function load() {
    setLoading(true);
    setError(null);
    try {
      const saved = await getTimetableSemesters();
      if (mounted.current) setSemesters(saved);
    } catch (err) {
      if (mounted.current) setError(err instanceof Error ? err.message : '저장된 학기를 불러오지 못했습니다.');
    } finally {
      if (mounted.current) setLoading(false);
    }
  }

  return (
    <section className="saved-timetable-picker" aria-label="저장된 시간표">
      <button type="button" className="pill" disabled={loading} onClick={() => void load()}>
        {loading ? '저장된 시간표 불러오는 중…' : '저장된 시간표 열기'}
      </button>
      {error !== null && <p role="alert">{error}</p>}
      {semesters !== null && (
        semesters.length === 0 ? <p>저장된 시간표가 없습니다.</p> : (
          <ul>
            {semesters.map((semester) => (
              <li key={semester}>
                <button type="button" className="pill" onClick={() => onSelect(semester)}>{semester} 열기</button>
              </li>
            ))}
          </ul>
        )
      )}
    </section>
  );
}
