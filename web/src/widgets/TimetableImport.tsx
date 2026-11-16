import { useId, useRef, useState } from 'react';
import { putTimetable } from '../lib/api.ts';
import { parseEclassCourseIds, parseTimetableHtml } from '../lib/fors/importTimetable.ts';
import type { Timetable } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { errorMessage, SaveMessage, type SaveState } from './SaveStatus.tsx';

const MAX_FILE_BYTES = 2 * 1024 * 1024;
const DAYS = ['', '월', '화', '수', '목', '금', '토', '일'];

export function TimetableImport({
  onImported,
}: {
  /** `courseIds`: eclass course ids derived from the file, by course name (may be empty). */
  onImported: (semester: string, courseIds: Record<string, string>) => Promise<boolean>;
}) {
  const inputId = useId();
  const titleId = useId();
  const [preview, setPreview] = useState<Timetable | null>(null);
  const [courseIds, setCourseIds] = useState<Record<string, string>>({});
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [reading, setReading] = useState(false);
  const [fileName, setFileName] = useState('');
  const selection = useRef(0);
  const busy = reading || state.kind === 'saving';

  async function select(file: File | undefined) {
    const current = ++selection.current;
    setPreview(null);
    setState({ kind: 'idle' });
    if (file === undefined) return;
    if (!/\.html?$/i.test(file.name) || file.size > MAX_FILE_BYTES) {
      setState({ kind: 'failed', message: '2MiB 이하의 .htm 또는 .html 파일을 선택하세요.' });
      return;
    }
    setReading(true);
    try {
      const html = await file.text();
      const parsed = parseTimetableHtml(html);
      const ids = parseEclassCourseIds(html);
      if (current === selection.current) {
        setPreview(parsed);
        setCourseIds(ids);
      }
    } catch (error) {
      if (current === selection.current) setState({ kind: 'failed', message: errorMessage(error) });
    } finally {
      if (current === selection.current) setReading(false);
    }
  }

  async function save() {
    if (preview === null || busy) return;
    setState({ kind: 'saving' });
    try {
      await putTimetable(preview.semester, preview.entries);
    } catch (error) {
      setState({ kind: 'failed', message: errorMessage(error) });
      return;
    }
    const refreshed = await requestRefresh('timetable', { semester: preview.semester });
    if (!await onImported(preview.semester, courseIds)) {
      setState({ kind: 'idle' });
      return;
    }
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    setPreview(null);
  }

  return (
    <section className="timetable-import" aria-labelledby={titleId}>
      <h3 id={titleId}>
        <a href="https://for-s.seoultech.ac.kr/view/login.jsp" target="_blank" rel="noopener noreferrer">
          수강신청확인서 가져오기
        </a>
      </h3>
      <p>HTM을 선택하세요. 최대 2MiB.</p>
      <div className="timetable-file-picker">
        <input
          id={inputId}
          className="timetable-file-input"
          type="file"
          accept=".htm,.html,text/html"
          disabled={busy}
          onChange={(event) => {
            const file = event.target.files?.[0];
            setFileName(file?.name ?? '');
            void select(file);
            event.target.value = '';
          }}
        />
        <label htmlFor={inputId} className="button timetable-file-label" aria-disabled={busy}>
          찾아보기
        </label>
        <span className="timetable-file-name">{fileName === '' ? '선택한 파일 없음' : fileName}</span>
      </div>
      {reading && <p role="status">파일을 읽는 중입니다…</p>}
      {preview !== null && (
        <>
          <p><strong>{preview.semester}</strong> · 수업 시간 {preview.entries.length}개</p>
          <section className="timetable-import-preview" aria-label="가져올 시간표 미리보기">
            <table>
              <thead><tr><th>과목</th><th>요일</th><th>시간</th><th>강의실</th><th>교수</th></tr></thead>
              <tbody>
                {preview.entries.map((entry, index) => (
                  // biome-ignore lint/suspicious/noArrayIndexKey: immutable import preview has no row identifiers
                  <tr key={index}>
                    <td>{entry.course}</td><td>{DAYS[entry.day]}</td>
                    <td>{entry.start}–{entry.end}</td><td>{entry.room}</td><td>{entry.professor}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </section>
          <p>반영하면 위 학기의 기존 시간표를 전체 교체합니다. 다른 학기는 유지됩니다.</p>
          <p>2021년 2학기부터의 통합 교시표를 적용합니다. 이전 학기는 주간 기준이므로 시간을 확인하세요.</p>
          <div className="actions">
            <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => void save()}>확인 후 이 학기에 반영</button>
            <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => setPreview(null)}>취소</button>
          </div>
        </>
      )}
      <SaveMessage state={state} />
    </section>
  );
}
