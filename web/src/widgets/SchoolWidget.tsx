import { caches } from '../lib/cache.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated } from './CacheStatus.tsx';

const ECLASS_URL = 'https://eclass.seoultech.ac.kr/';
const FORS_URL = 'https://for-s.seoultech.ac.kr/';

/**
 * School shortcuts and status. eclass and FOR-S are not connected to this page:
 * it has no school login session and nothing here asks a school site for data.
 * What is shown is only what the server already stores (the timetable), and
 * the missing connection is stated instead of being filled with sample data.
 */
export function SchoolWidget() {
  const timetable = useCached(caches.timetable);

  return (
    <div className="school-widget">
      <section aria-label="eclass">
        <h3>eclass</h3>
        <p>
          과목·공지·할 일·메시지 연동은 아직 없습니다. 학교 사이트를 직접 여세요:{' '}
          <a href={ECLASS_URL} target="_blank" rel="noopener noreferrer">
            eclass
          </a>
        </p>
      </section>
      <section aria-label="시간표">
        <h3>시간표 (FOR-S)</h3>
        <p>
          FOR-S에서 가져오는 기능은 아직 없습니다. 서버에 저장된 시간표는 시간표 위젯에 표시됩니다:{' '}
          <a href={FORS_URL} target="_blank" rel="noopener noreferrer">
            FOR-S
          </a>
        </p>
        <CacheStatus cached={timetable} label="시간표" />
        {timetable.data !== null && (
          <p>
            {timetable.data.semester} 학기 · 수업 시간 {timetable.data.entries.length}개 (서버 저장본)
          </p>
        )}
        <LastUpdated cached={timetable} />
      </section>
    </div>
  );
}
