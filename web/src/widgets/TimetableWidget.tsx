import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { isSemester } from '../lib/api.ts';
import { getTimetableCache } from '../lib/cache.ts';
import { courseIdOf, openEclassCourse, readCourseIds, withCourseIds } from '../lib/orcaEclass.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated, RefreshButton } from './CacheStatus.tsx';
import { OrcaEclassConnection } from './OrcaEclassConnection.tsx';
import { SavedTimetablePicker } from './SavedTimetablePicker.tsx';
import { TimetableEditor } from './TimetableEditor.tsx';
import { TimetableGrid } from './TimetableGrid.tsx';
import { TimetableImport } from './TimetableImport.tsx';
import type { WidgetProps } from './types.ts';

const TERM_LABELS: Record<string, string> = { '1': '1학기', '2': '2학기', summer: '여름학기', winter: '겨울학기' };

function semesterLabel(semester: string): string {
  const [year, term] = semester.split('-');
  return `${year}년 ${TERM_LABELS[term ?? ''] ?? term}`;
}

/** Semester comes from the imported confirmation; editing lives behind the header pencil. */
export function TimetableWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const configured = typeof instance.config.semester === 'string' ? instance.config.semester : null;
  const semester = configured !== null && isSemester(configured) ? configured : null;
  const cached = useCached(semester === null ? null : getTimetableCache(semester));
  const [editing, setEditing] = useState(false);
  const data = cached.data;
  const courseIds = readCourseIds(instance.config, semester);
  const courseNames = [...new Set((data?.entries ?? []).map((entry) => entry.course).filter((name) => name !== ''))];
  const unlinked = courseNames.filter((name) => courseIdOf(courseIds, name) === null);
  const [opening, setOpening] = useState<string | null>(null);
  const [openNote, setOpenNote] = useState<{ kind: 'info' | 'error'; text: string } | null>(null);
  const openingNow = useRef(false);
  const mounted = useRef(true);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  // A message about another semester's course must not linger.
  // biome-ignore lint/correctness/useExhaustiveDependencies: reset only when the semester changes
  useEffect(() => setOpenNote(null), [semester]);

  async function openCourse(course: string) {
    const id = courseIdOf(courseIds, course);
    if (id === null || openingNow.current) return;
    openingNow.current = true;
    setOpening(course);
    setOpenNote(null);
    try {
      await openEclassCourse(id);
      if (mounted.current) setOpenNote({ kind: 'info', text: `Orca eclass에서 '${course}' 강의실을 열었습니다.` });
    } catch (err) {
      if (mounted.current) {
        setOpenNote({ kind: 'error', text: err instanceof Error ? err.message : '강의실을 열지 못했습니다.' });
      }
    } finally {
      openingNow.current = false;
      if (mounted.current) setOpening(null);
    }
  }

  useEffect(() => {
    if (semester === null) return;
    const stopTracking = trackRefreshTarget('timetable', { semester });
    void requestRefresh('timetable', { semester });
    return stopTracking;
  }, [semester]);

  const editButton = (
    <button
      type="button"
      className="timetable-edit-toggle"
      aria-label={editing ? '시간표 편집 닫기' : '시간표 편집'}
      aria-expanded={editing}
      onClick={() => setEditing((open) => !open)}
    >
      <svg viewBox="0 0 24 24" width="18" height="18" fill="none" stroke="currentColor" strokeWidth="1.7" aria-hidden="true">
        <path d="m15 5 4 4M4 20l4-1 12-12a2.8 2.8 0 0 0-4-4L4 15l-1 6Z" />
      </svg>
    </button>
  );

  return (
    <div className="timetable-widget">
      {headerActionsTarget ? createPortal(editButton, headerActionsTarget) : editButton}
      {semester !== null && <p className="timetable-semester">{semesterLabel(semester)}</p>}
      {editing ? (
        <div className="timetable-edit-panel">
          <SavedTimetablePicker onSelect={(next) => {
            onConfigChange({ ...instance.config, semester: next });
            setEditing(false);
          }} />
          <TimetableImport onImported={(next) => {
            onConfigChange({ ...instance.config, semester: next });
            setEditing(false);
          }} />
          {data !== null && semester !== null ? (
            <>
              <TimetableEditor
                key={semester}
                semester={semester}
                entries={data.entries}
                onSaved={() => setEditing(false)}
              />
              <OrcaEclassConnection
                key={`orca-${semester}`}
                semester={semester}
                courseNames={courseNames}
                saved={courseIds}
                onSave={(ids) => onConfigChange(withCourseIds(instance.config, semester, ids))}
              />
            </>
          ) : (
            <p>수강신청확인서를 가져온 뒤 과목을 수정할 수 있습니다.</p>
          )}
        </div>
      ) : semester === null ? (
        <p>제목 오른쪽 연필을 눌러 수강신청확인서를 가져오세요.</p>
      ) : data === null ? (
        <p>이 학기의 시간표를 아직 가져오지 못했습니다.</p>
      ) : data.entries.length === 0 ? (
        <p>저장된 과목이 없습니다. 연필을 눌러 과목을 추가하거나 HTML을 가져오세요.</p>
      ) : (
        <>
          <TimetableGrid
            entries={data.entries}
            courseIds={courseIds}
            onOpenCourse={(course) => void openCourse(course)}
            opening={opening}
          />
          {openNote !== null && (
            <p className="timetable-orca-note" role={openNote.kind === 'error' ? 'alert' : 'status'}>
              {openNote.text}
            </p>
          )}
          {unlinked.length > 0 && (
            <p className="timetable-orca-hint">
              {unlinked.length === courseNames.length
                ? '과목을 눌러 Orca eclass 강의실을 열려면 연필의 "Orca eclass 연결"에서 과목을 연결하세요.'
                : `Orca eclass에 연결되지 않은 과목(${unlinked.length}개)은 눌러도 열리지 않습니다. 연필의 "Orca eclass 연결"에서 연결하세요.`}
            </p>
          )}
        </>
      )}
      <CacheStatus cached={cached} label="시간표" />
      {semester !== null && (
        <div className="actions">
          <RefreshButton onRefresh={() => requestRefresh('timetable', { semester })} />
          <LastUpdated cached={cached} />
        </div>
      )}
    </div>
  );
}
