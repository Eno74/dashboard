import { type FormEvent, useState } from 'react';
import type { CalendarEvent, CalendarEventInput } from '../lib/model.ts';
import { type EventForm, eventToForm, formToInput, newEventForm, timeLabel } from './calendarMonth.ts';
import { CardState } from './Card.tsx';

interface Editing {
  /** null while adding a new event. */
  event: CalendarEvent | null;
  form: EventForm;
}

/**
 * One day's events. A row opens the editor for that event; "추가" opens an empty one for the
 * day. The parent saves; the editor stays open with its input when a save fails.
 */
export function CalendarDayEvents({
  dayKey,
  events,
  loaded,
  busy,
  onEditingChange,
  onCreate,
  onUpdate,
  onDelete,
}: {
  dayKey: string;
  events: readonly CalendarEvent[];
  /** False until the first fetch, so "no events" is not claimed early. */
  loaded: boolean;
  busy: boolean;
  onEditingChange?: (editing: boolean) => void;
  onCreate: (input: CalendarEventInput) => Promise<boolean>;
  onUpdate: (event: CalendarEvent, input: CalendarEventInput) => Promise<boolean>;
  onDelete: (event: CalendarEvent) => Promise<boolean>;
}) {
  const [editing, setEditingState] = useState<Editing | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);

  function setEditing(next: Editing | null) {
    setEditingState(next);
    setProblem(null);
    setConfirmDelete(false);
    onEditingChange?.(next !== null);
  }

  function change(patch: Partial<EventForm>) {
    setEditingState((current) => {
      if (current === null) return current;
      const form = { ...current.form, ...patch };
      // Moving the start past the end drags the end along.
      if (patch.startDate !== undefined && form.endDate < form.startDate) form.endDate = form.startDate;
      return { ...current, form };
    });
    setProblem(null);
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (editing === null || busy) return;
    const input = formToInput(editing.form);
    if ('error' in input) {
      setProblem(input.error);
      return;
    }
    const saved = editing.event === null ? await onCreate(input) : await onUpdate(editing.event, input);
    if (saved) setEditing(null);
  }

  async function remove() {
    if (editing?.event == null || busy) return;
    if (!confirmDelete) {
      setConfirmDelete(true);
      return;
    }
    if (await onDelete(editing.event)) setEditing(null);
  }

  if (editing !== null) {
    const { form } = editing;
    return (
      <form className="calendar-editor" onSubmit={submit} aria-label={editing.event === null ? '일정 추가' : '일정 수정'}>
        <input
          type="text"
          className="calendar-editor-title"
          value={form.title}
          placeholder="제목"
          aria-label="제목"
          maxLength={500}
          // biome-ignore lint/a11y/noAutofocus: the editor opens on an explicit click and starts with the title
          autoFocus
          disabled={busy}
          onChange={(event) => change({ title: event.target.value })}
        />
        <label className="calendar-editor-check">
          <input type="checkbox" checked={form.allDay} disabled={busy} onChange={(event) => change({ allDay: event.target.checked })} />
          종일
        </label>
        <div className="calendar-editor-row">
          <span>시작</span>
          <input type="date" aria-label="시작 날짜" value={form.startDate} disabled={busy} onChange={(event) => change({ startDate: event.target.value })} />
          {!form.allDay && (
            <input type="time" aria-label="시작 시간" value={form.startTime} disabled={busy} onChange={(event) => change({ startTime: event.target.value })} />
          )}
        </div>
        <div className="calendar-editor-row">
          <span>종료</span>
          <input type="date" aria-label="종료 날짜" value={form.endDate} disabled={busy} onChange={(event) => change({ endDate: event.target.value })} />
          {!form.allDay && (
            <input type="time" aria-label="종료 시간" value={form.endTime} disabled={busy} onChange={(event) => change({ endTime: event.target.value })} />
          )}
        </div>
        <input
          type="text"
          value={form.location}
          placeholder="장소 (선택)"
          aria-label="장소"
          maxLength={1000}
          disabled={busy}
          onChange={(event) => change({ location: event.target.value })}
        />
        {problem !== null && <p className="calendar-editor-problem" role="alert">{problem}</p>}
        <div className="calendar-editor-actions">
          <button type="submit" className="pill pill-primary" disabled={busy}>저장</button>
          <button type="button" className="pill pill-quiet" disabled={busy} onClick={() => setEditing(null)}>취소</button>
          {editing.event !== null && (
            <button type="button" className="pill pill-danger" disabled={busy} onClick={() => void remove()}>
              {confirmDelete ? '정말 삭제' : '삭제'}
            </button>
          )}
        </div>
      </form>
    );
  }

  return (
    <>
      {loaded && events.length === 0 && <CardState kind="empty">이 날은 일정이 없습니다.</CardState>}
      <ul className="calendar-list">
        {events.map((event) => (
          <li key={event.id}>
            <button
              type="button"
              className="calendar-event calendar-event-button"
              disabled={busy}
              aria-label={`${event.title} 수정`}
              onClick={() => setEditing({ event, form: eventToForm(event) })}
            >
              <span className="calendar-time">{timeLabel(event)}</span>
              <span className="calendar-title">{event.title}</span>
              {event.location !== undefined && event.location !== '' && (
                <span className="calendar-location">{event.location}</span>
              )}
            </button>
          </li>
        ))}
      </ul>
      <button type="button" className="pill pill-quiet calendar-add" disabled={busy} onClick={() => setEditing({ event: null, form: newEventForm(dayKey) })}>
        + 일정 추가
      </button>
    </>
  );
}
