import { useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { isSemester } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated, RefreshButton } from './CacheStatus.tsx';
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
  const cached = useCached(caches.timetable);
  const [editing, setEditing] = useState(false);
  // Never expose another semester's singleton cache as the current editable timetable.
  const data = cached.data?.semester === semester ? cached.data : null;

  useEffect(() => {
    if (semester !== null) void requestRefresh('timetable', { semester });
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
          <TimetableImport onImported={(next) => {
            onConfigChange({ ...instance.config, semester: next });
            setEditing(false);
          }} />
          {data !== null && semester !== null ? (
            <TimetableEditor
              key={semester}
              semester={semester}
              entries={data.entries}
              onSaved={() => setEditing(false)}
            />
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
        <TimetableGrid entries={data.entries} />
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
