import { useRef, useState } from 'react';
import { putTimetable } from '../lib/api.ts';
import type { TimetableEntry, Weekday } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { errorMessage, SaveMessage, type SaveState } from './SaveStatus.tsx';

const DAY_NAMES = ['월', '화', '수', '목', '금', '토', '일'] as const;
const TIME = /^([01]\d|2[0-3]):[0-5]\d$/;

interface Row {
  id: number;
  course: string;
  day: Weekday;
  start: string;
  end: string;
  room: string;
  professor: string;
  subjectCode: string;
  section: string;
}

function validate(rows: readonly Row[]): string | null {
  for (const [index, row] of rows.entries()) {
    const label = `${index + 1}번째 수업`;
    if (row.course.trim() === '') return `${label}: 과목명을 입력하세요.`;
    if (!TIME.test(row.start) || !TIME.test(row.end)) return `${label}: 시간은 HH:MM 형식(예: 09:00)으로 입력하세요.`;
    if (row.start >= row.end) return `${label}: 시작 시간이 종료 시간보다 빨라야 합니다.`;
  }
  return null;
}

export function TimetableEditor({
  semester,
  entries,
  onSaved,
}: {
  semester: string | null;
  entries: readonly TimetableEntry[];
  onSaved: () => void;
}) {
  const nextId = useRef(entries.length);
  const [rows, setRows] = useState<Row[]>(() => entries.map((entry, id) => ({ ...entry, id })));
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [problem, setProblem] = useState<string | null>(null);
  const busy = state.kind === 'saving';

  if (semester === null) {
    return (
      <section className="timetable-editor" aria-label="시간표 직접 편집">
        <p>저장된 학기가 없습니다. 먼저 수강신청확인서 HTML을 가져오면 과목을 직접 고칠 수 있습니다.</p>
      </section>
    );
  }

  function update(id: number, patch: Partial<Omit<Row, 'id'>>) {
    setRows((current) => current.map((row) => (row.id === id ? { ...row, ...patch } : row)));
    setProblem(null);
  }

  function add() {
    const id = nextId.current++;
    setRows((current) => [...current, { id, course: '', day: 1, start: '09:00', end: '10:00', room: '', professor: '', subjectCode: '', section: '' }]);
    setProblem(null);
  }

  async function save() {
    if (semester === null || busy) return;
    const invalid = validate(rows);
    setProblem(invalid);
    if (invalid !== null) return;
    setState({ kind: 'saving' });
    try {
      await putTimetable(
        semester,
        rows.map((row) => ({
          course: row.course.trim(),
          day: row.day,
          start: row.start,
          end: row.end,
          room: row.room.trim(),
          professor: row.professor.trim(),
          subjectCode: row.subjectCode,
          section: row.section,
        })),
      );
    } catch (error) {
      setState({ kind: 'failed', message: errorMessage(error) });
      return;
    }
    const refreshed = await requestRefresh('timetable', { semester });
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    if (refreshed) onSaved();
  }

  return (
    <section className="timetable-editor" aria-label="시간표 직접 편집">
      <h3>{semester} 시간표 편집</h3>
      <p>저장하면 {semester} 학기의 기존 시간표 전체가 아래 목록으로 교체됩니다. 다른 학기는 유지됩니다.</p>
      {rows.length === 0 && <p>수업이 없습니다. 수업 추가를 눌러 입력하세요.</p>}
      <ul className="timetable-edit-list">
        {rows.map((row, index) => (
          <li key={row.id}>
            <fieldset className="timetable-edit-row" disabled={busy}>
              <legend>{index + 1}번째 수업</legend>
              <label>
                과목
                <input value={row.course} onChange={(event) => update(row.id, { course: event.target.value })} />
              </label>
              <label>
                요일
                <select
                  value={row.day}
                  onChange={(event) => update(row.id, { day: Number(event.target.value) as Weekday })}
                >
                  {DAY_NAMES.map((name, i) => (
                    <option key={name} value={i + 1}>{name}</option>
                  ))}
                </select>
              </label>
              <label>
                시작 (HH:MM)
                <input
                  value={row.start}
                  inputMode="numeric"
                  placeholder="09:00"
                  onChange={(event) => update(row.id, { start: event.target.value })}
                />
              </label>
              <label>
                종료 (HH:MM)
                <input
                  value={row.end}
                  inputMode="numeric"
                  placeholder="10:00"
                  onChange={(event) => update(row.id, { end: event.target.value })}
                />
              </label>
              <label>
                강의실
                <input value={row.room} onChange={(event) => update(row.id, { room: event.target.value })} />
              </label>
              <label>
                교수
                <input value={row.professor} onChange={(event) => update(row.id, { professor: event.target.value })} />
              </label>
              <button
                type="button"
                className="pill"
                aria-label={`${index + 1}번째 수업 삭제${row.course.trim() === '' ? '' : ` (${row.course.trim()})`}`}
                onClick={() => {
                  setRows((current) => current.filter((r) => r.id !== row.id));
                  setProblem(null);
                }}
              >
                삭제
              </button>
            </fieldset>
          </li>
        ))}
      </ul>
      {problem !== null && <p role="alert">{problem}</p>}
      <div className="actions">
        <button type="button" className="pill pill-quiet" disabled={busy} onClick={add}>수업 추가</button>
        <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => void save()}>
          {semester} 시간표 전체 저장
        </button>
      </div>
      <SaveMessage state={state} />
    </section>
  );
}
