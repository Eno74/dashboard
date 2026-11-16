import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { putTimetableSettings } from '../lib/api.ts';
import { caches, getTimetableCache } from '../lib/cache.ts';
import {
  adoptDeviceTimetableConfig,
  type CourseIds,
  courseIdOf,
  courseIdsFromEntries,
  openEclassCourse,
  readCourseIds,
  withCourseIds,
  withoutAutomatic,
} from '../lib/eclassCourses.ts';
import type { TimetableSettings } from '../lib/model.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated, RefreshButton } from './CacheStatus.tsx';
import { EclassCourseLinks } from './EclassCourseLinks.tsx';
import { SavedTimetablePicker } from './SavedTimetablePicker.tsx';
import { errorMessage, Toast } from './SaveStatus.tsx';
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
  const settingsCache = useCached(caches.timetableSettings);
  const settings = settingsCache.data;
  const semester = settings?.semester ?? null;
  const cached = useCached(semester === null ? null : getTimetableCache(semester));
  const [editing, setEditing] = useState(false);
  const data = cached.data;
  const automaticIds: CourseIds = semester === null || data === null ? {} : courseIdsFromEntries(semester, data.entries);
  const manualIds = readCourseIds(settings?.eclassCourses ?? {}, semester);
  // A link entered by hand wins over the id derived from the saved course code and section.
  const courseIds: CourseIds = { ...automaticIds, ...manualIds };
  const courseNames = [...new Set((data?.entries ?? []).map((entry) => entry.course).filter((name) => name !== ''))];
  const unlinked = courseNames.filter((name) => courseIdOf(courseIds, name) === null);
  const [openNote, setOpenNote] = useState<string | null>(null);
  const saving = useRef(false);
  const [busy, setBusy] = useState(false);
  const [saveNote, setSaveNote] = useState<string | null>(null);

  useEffect(() => {
    void requestRefresh('timetableSettings');
  }, []);

  useEffect(() => {
    if (saving.current) return;
    const adoption = adoptDeviceTimetableConfig(settings, instance.config);
    if (!adoption.strip) return;
    const strip = () => {
      const config = { ...instance.config };
      delete config.semester;
      delete config.eclassCourses;
      onConfigChange(config);
    };
    if (adoption.upload === null) {
      strip();
      return;
    }
    const upload = adoption.upload;
    saving.current = true;
    setBusy(true);
    void (async () => {
      try {
        await putTimetableSettings(upload);
        const refreshed = await requestRefresh('timetableSettings');
        strip();
        setSaveNote(refreshed ? null : '설정은 저장했지만 다시 가져오지 못했습니다. 새로고침해 주세요.');
      } catch (error) {
        setSaveNote(errorMessage(error));
      } finally {
        saving.current = false;
        setBusy(false);
      }
    })();
  }, [settings, instance.config, onConfigChange]);

  async function saveSettings(next: TimetableSettings): Promise<boolean> {
    if (saving.current) return false;
    saving.current = true;
    setBusy(true);
    setSaveNote(null);
    try {
      await putTimetableSettings(next);
      const refreshed = await requestRefresh('timetableSettings');
      if (!refreshed) setSaveNote('설정은 저장했지만 다시 가져오지 못했습니다. 새로고침해 주세요.');
      return true;
    } catch (error) {
      setSaveNote(errorMessage(error));
      return false;
    } finally {
      saving.current = false;
      setBusy(false);
    }
  }

  // A message about another semester's course must not linger.
  // biome-ignore lint/correctness/useExhaustiveDependencies: reset only when the semester changes
  useEffect(() => setOpenNote(null), [semester]);

  function openCourse(course: string) {
    const id = courseIdOf(courseIds, course);
    if (id === null) return;
    openEclassCourse(id);
    setOpenNote(`새 탭에서 '${course}' 강의실을 열었습니다. 열리지 않으면 eclass에 로그인했는지 확인하세요.`);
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
        <fieldset className="timetable-edit-panel" disabled={busy || settings === null} style={{ border: 0, margin: 0, padding: 0 }}>
          <SavedTimetablePicker onSelect={async (next) => {
            if (settings !== null && await saveSettings({ ...settings, semester: next })) setEditing(false);
          }} />
          <TimetableImport onImported={async (imported) => {
            if (settings === null) return false;
            // Links equal to the ids the saved entries now give are redundant; only real overrides stay.
            const manual = withoutAutomatic(
              readCourseIds(settings.eclassCourses, imported.semester),
              courseIdsFromEntries(imported.semester, imported.entries),
            );
            const saved = await saveSettings({
              semester: imported.semester,
              eclassCourses: withCourseIds(settings.eclassCourses, imported.semester, manual),
            });
            if (saved) setEditing(false);
            return saved;
          }} />
          {data !== null && semester !== null ? (
            <>
              <TimetableEditor
                key={semester}
                semester={semester}
                entries={data.entries}
                onSaved={() => setEditing(false)}
              />
              <EclassCourseLinks
                key={`eclass-${semester}`}
                semester={semester}
                courseNames={courseNames}
                saved={manualIds}
                automatic={automaticIds}
                onSave={(ids) => settings === null ? Promise.resolve(false) : saveSettings({
                  ...settings, eclassCourses: withCourseIds(settings.eclassCourses, semester, ids),
                })}
              />
            </>
          ) : (
            <p>수강신청확인서를 가져온 뒤 과목을 수정할 수 있습니다.</p>
          )}
        </fieldset>
      ) : semester === null ? (
        <p>제목 오른쪽 연필을 눌러 수강신청확인서를 가져오세요.</p>
      ) : data === null ? (
        <p>이 학기의 시간표를 아직 가져오지 못했습니다.</p>
      ) : data.entries.length === 0 ? (
        <p>저장된 과목이 없습니다. 연필을 눌러 과목을 추가하거나 HTML을 가져오세요.</p>
      ) : (
        <>
          <TimetableGrid entries={data.entries} courseIds={courseIds} onOpenCourse={openCourse} />
          {openNote !== null && (
            <p className="timetable-eclass-note" role="status">
              {openNote}
            </p>
          )}
          {unlinked.length > 0 && (
            <p className="timetable-eclass-hint">
              {unlinked.length === courseNames.length
                ? '과목을 눌러 eclass 강의실을 열려면 수강신청확인서를 다시 가져오세요. 과목코드로 강의실이 자동 연결됩니다. 직접 연결은 연필의 "eclass 강의실 연결"에서 합니다.'
                : `강의실이 연결되지 않은 과목(${unlinked.length}개)은 눌러도 열리지 않습니다. 연필의 "eclass 강의실 연결"에서 연결하세요.`}
            </p>
          )}
        </>
      )}
      {busy && <Toast>시간표 설정을 저장하는 중입니다…</Toast>}
      {saveNote !== null && <Toast alert>{saveNote}</Toast>}
      <CacheStatus cached={settingsCache} label="시간표 설정" />
      <CacheStatus cached={cached} label="시간표" />
      <div className="actions">
        <RefreshButton onRefresh={async () => {
          const refreshed = await requestRefresh('timetableSettings');
          const selected = caches.timetableSettings.get().data?.semester;
          const timetableRefreshed = selected == null || await requestRefresh('timetable', { semester: selected });
          return refreshed && timetableRefreshed;
        }} />
        {semester !== null && <LastUpdated cached={cached} />}
      </div>
    </div>
  );
}
