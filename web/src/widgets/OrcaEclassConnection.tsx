import { useEffect, useId, useRef, useState } from 'react';
import {
  autoMatch,
  type CourseIds,
  courseIdOf,
  type EclassCourse,
  listEclassCourses,
} from '../lib/orcaEclass.ts';

type Note = { kind: 'info'; text: string } | { kind: 'error'; text: string };

/** The links of this semester's current courses, as a map keyed by course name. */
function pick(saved: CourseIds, names: readonly string[]): Map<string, string> {
  const picked = new Map<string, string>();
  for (const name of names) {
    const id = courseIdOf(saved, name);
    if (id !== null) picked.set(name, id);
  }
  return picked;
}

/**
 * Pairs each timetable course with a course of the eclass tab open in Orca. Nothing is requested
 * until the user presses the connect button; links of this semester are saved only on request.
 */
export function OrcaEclassConnection({
  semester,
  courseNames,
  saved,
  onSave,
}: {
  semester: string;
  /** Distinct course names on this semester's timetable. */
  courseNames: readonly string[];
  saved: CourseIds;
  onSave: (ids: CourseIds) => void;
}) {
  const titleId = useId();
  const [courses, setCourses] = useState<EclassCourse[] | null>(null);
  const [draft, setDraft] = useState<Map<string, string>>(() => pick(saved, courseNames));
  const [loading, setLoading] = useState(false);
  const [note, setNote] = useState<Note | null>(null);
  const request = useRef(0);
  const savedLinks = pick(saved, courseNames);
  const dirty = draft.size !== savedLinks.size || [...draft].some(([name, id]) => savedLinks.get(name) !== id);

  useEffect(
    () => () => {
      request.current += 1;
    },
    [],
  );

  async function connect() {
    if (loading) return;
    const current = ++request.current;
    setLoading(true);
    setNote(null);
    try {
      const list = await listEclassCourses();
      if (current !== request.current) return;
      const added = autoMatch(courseNames, list, semester, Object.fromEntries(draft));
      setCourses(list);
      setDraft((links) => new Map([...links, ...added]));
      const sameSemester = list.filter((course) => course.semester === semester).length;
      setNote({
        kind: 'info',
        text:
          sameSemester === 0
            ? '이 학기의 강의를 Orca eclass 메인 화면에서 찾지 못했습니다. 아래에서 직접 고를 수 있는 강의만 표시됩니다.'
            : added.length > 0
              ? `이름이 정확히 같은 ${added.length}개 과목을 자동으로 연결했습니다. 확인한 뒤 저장하세요.`
              : '강의 목록을 불러왔습니다. 과목마다 강의를 고른 뒤 저장하세요.',
      });
    } catch (err) {
      if (current === request.current) {
        setNote({ kind: 'error', text: err instanceof Error ? err.message : 'Orca eclass 강의 목록을 가져오지 못했습니다.' });
      }
    } finally {
      if (current === request.current) setLoading(false);
    }
  }

  function choose(name: string, id: string) {
    setDraft((links) => {
      const next = new Map(links);
      if (id === '') next.delete(name);
      else next.set(name, id);
      return next;
    });
    setNote(null);
  }

  function commit(links: ReadonlyMap<string, string>, text: string) {
    setDraft(new Map(links));
    onSave(Object.fromEntries(links));
    setNote({ kind: 'info', text });
  }

  const listedIds = new Set(courses?.map((course) => course.id));
  const sameSemester = courses?.filter((course) => course.semester === semester) ?? [];
  const otherUnknown = courses?.filter((course) => course.semester === null) ?? [];
  const titleCount = new Map<string, number>();
  for (const course of courses ?? []) titleCount.set(course.title, (titleCount.get(course.title) ?? 0) + 1);
  const label = (course: EclassCourse) =>
    (titleCount.get(course.title) ?? 0) > 1 ? `${course.title} (${course.id})` : course.title;
  const unlisted = courses === null ? [] : [...draft].filter(([, id]) => !listedIds.has(id));

  return (
    <section className="orca-eclass" aria-labelledby={titleId}>
      <h3 id={titleId}>Orca eclass 연결</h3>
      <p>
        Orca에서 이미 로그인한 eclass 탭에서 시간표의 과목을 누르면 그 강의실을 엽니다. 비밀번호와 쿠키는 쓰지 않습니다.
        연결하기 전에 이 PC에서 서비스(<code>node scripts/orca-eclass-bridge.mjs</code>)를 실행해 두세요.
      </p>
      <div className="orca-eclass-actions">
        <button type="button" className="pill" onClick={() => void connect()} disabled={loading}>
          {loading ? '불러오는 중…' : 'Orca eclass 연결'}
        </button>
      </div>
      {note !== null && (
        <p className="orca-eclass-note" role={note.kind === 'error' ? 'alert' : 'status'}>
          {note.text}
        </p>
      )}
      {courseNames.length === 0 ? (
        <p>연결할 과목이 없습니다.</p>
      ) : (
        <ul className="orca-eclass-list">
          {courseNames.map((name) => {
            const id = draft.get(name) ?? '';
            if (courses === null) {
              return (
                <li key={name} className="orca-eclass-row">
                  <span className="orca-eclass-course">{name}</span>
                  <span className="orca-eclass-state">{id === '' ? '연결 안 됨' : '연결됨'}</span>
                </li>
              );
            }
            const isListed = id === '' || listedIds.has(id);
            return (
              <li key={name} className="orca-eclass-row">
                <label>
                  <span className="orca-eclass-course">{name}</span>
                  <select value={id} onChange={(event) => choose(name, event.target.value)}>
                    <option value="">연결 안 함</option>
                    {!isListed && <option value={id}>목록에 없는 연결 ({id})</option>}
                    {sameSemester.map((course) => (
                      <option key={course.id} value={course.id}>
                        {label(course)}
                      </option>
                    ))}
                    {otherUnknown.length > 0 && (
                      <optgroup label="학기를 알 수 없는 강의">
                        {otherUnknown.map((course) => (
                          <option key={course.id} value={course.id}>
                            {label(course)}
                          </option>
                        ))}
                      </optgroup>
                    )}
                  </select>
                </label>
              </li>
            );
          })}
        </ul>
      )}
      {unlisted.length > 0 && (
        <p className="orca-eclass-note" role="status">
          {unlisted.length}개 연결이 현재 Orca eclass 강의 목록에 없습니다. 다른 계정이나 학기의 강의일 수 있습니다.
        </p>
      )}
      <div className="orca-eclass-actions">
        <button
          type="button"
          className="pill"
          disabled={!dirty}
          onClick={() => commit(draft, `${draft.size}개 과목의 연결을 적용했습니다. 배치 저장 상태를 확인하세요.`)}
        >
          연결 저장
        </button>
        <button
          type="button"
          className="pill"
          disabled={unlisted.length === 0}
          onClick={() => {
            const listed = new Map([...draft].filter(([, id]) => listedIds.has(id)));
            commit(listed, '목록에 없는 연결을 해제했습니다.');
          }}
        >
          목록에 없는 연결 해제
        </button>
        <button
          type="button"
          className="pill"
          disabled={draft.size === 0 && savedLinks.size === 0}
          onClick={() => commit(new Map(), '이 학기의 연결을 모두 해제했습니다.')}
        >
          이 학기 연결 모두 해제
        </button>
      </div>
    </section>
  );
}
