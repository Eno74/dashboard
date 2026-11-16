import { type FormEvent, useId, useState } from 'react';
import { type CourseIds, courseIdOf, parseCourseId, withoutAutomatic } from '../lib/eclassCourses.ts';

type Note = { kind: 'info' | 'error'; text: string };

/**
 * Course links of one semester. Courses imported from the confirmation get an automatic id from
 * their saved course code and section; an input here overrides it, and only those overrides are
 * saved (an empty input or one equal to the automatic id stores nothing). Saved only when every
 * non-empty input holds a valid id.
 */
export function EclassCourseLinks({
  semester,
  courseNames,
  saved,
  automatic,
  onSave,
}: {
  semester: string;
  /** Distinct course names on this semester's timetable. */
  courseNames: readonly string[];
  saved: CourseIds;
  /** Ids derived from the saved timetable; shown as placeholders and used while an input is empty. */
  automatic: CourseIds;
  onSave: (ids: CourseIds) => Promise<boolean>;
}) {
  const titleId = useId();
  const [inputs, setInputs] = useState<ReadonlyMap<string, string>>(
    () => new Map(courseNames.map((name) => [name, courseIdOf(withoutAutomatic(saved, automatic), name) ?? ''])),
  );
  const [note, setNote] = useState<Note | null>(null);
  const [saving, setSaving] = useState(false);

  function change(name: string, value: string) {
    setInputs((current) => new Map(current).set(name, value));
    setNote(null);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (saving) return;
    const ids = new Map<string, string>();
    const invalid: string[] = [];
    for (const name of courseNames) {
      const text = inputs.get(name)?.trim() ?? '';
      if (text === '') continue;
      const id = parseCourseId(text);
      if (id === null) invalid.push(name);
      else ids.set(name, id);
    }
    if (invalid.length > 0) {
      setNote({ kind: 'error', text: `강의실 번호를 알아볼 수 없습니다: ${invalid.join(', ')}` });
      return;
    }
    setSaving(true);
    setNote(null);
    const manual = withoutAutomatic(Object.fromEntries(ids), automatic);
    const saved = await onSave(manual);
    setSaving(false);
    if (!saved) return;
    setInputs(new Map(courseNames.map((name) => [name, courseIdOf(manual, name) ?? ''])));
    setNote({ kind: 'info', text: `직접 입력한 연결 ${Object.keys(manual).length}개를 저장했습니다.` });
  }

  return (
    <section className="eclass-links" aria-labelledby={titleId}>
      <h3 id={titleId}>eclass 강의실 연결</h3>
      <p>
        수강신청확인서로 가져온 과목은 과목코드와 강좌번호로 강의실 번호를 자동으로 만듭니다(칸에 흐리게 보이는 번호).
        다른 강의실로 연결하려면 KJKEY 값(A로 시작)이나 강의실 주소를 붙여 넣고, 칸을 비우면 자동 번호를 씁니다. 과목을
        누르면 이 브라우저의 새 탭에서 eclass 강의실을 엽니다(eclass에 로그인되어 있어야 합니다).
      </p>
      {courseNames.length === 0 ? (
        <p>연결할 과목이 없습니다.</p>
      ) : (
        <form onSubmit={submit}>
          <ul className="eclass-links-list">
            {courseNames.map((name) => {
              const auto = courseIdOf(automatic, name);
              return (
                <li key={name} className="eclass-links-row">
                  <label>
                    <span className="eclass-links-course">{name}</span>
                    <input
                      type="text"
                      name={`eclass-${semester}-${name}`}
                      value={inputs.get(name) ?? ''}
                      placeholder={auto === null ? 'A2026… 또는 강의실 주소' : `자동 ${auto}`}
                      autoComplete="off"
                      spellCheck={false}
                      disabled={saving}
                      onChange={(event) => change(name, event.target.value)}
                    />
                  </label>
                </li>
              );
            })}
          </ul>
          {note !== null && (
            <p className="eclass-links-note" role={note.kind === 'error' ? 'alert' : 'status'}>
              {note.text}
            </p>
          )}
          <div className="eclass-links-actions">
            <button type="submit" className="pill" disabled={saving}>
              연결 저장
            </button>
          </div>
        </form>
      )}
    </section>
  );
}
