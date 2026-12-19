import { type FormEvent, useEffect, useRef, useState } from 'react';
import { createTodo, deleteTodo, updateTodo } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { finishJump, revealElement, useJump } from '../lib/jump.ts';
import type { Todo } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';
import { setShowsAll, ShowMore, showsAll } from './ShowMore.tsx';
import type { WidgetProps } from './types.ts';

/** Id of an item shown before the server assigned one; never sent to the server. */
const UNSAVED_ID = -1;
/** Rows shown until the list is opened with "show more". */
const TODO_ROWS = 6;

/**
 * Shared to-do list. Every change is one server write shown on screen first;
 * a rejected write puts the server list back, and only an accepted one counts as saved.
 */
export function TodoWidget({ instance, onConfigChange }: WidgetProps) {
  const cached = useCached(caches.todos);
  const [pending, setPending] = useState<Todo[] | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [title, setTitle] = useState('');

  useEffect(() => {
    void requestRefresh('todos');
  }, []);

  const todos = pending ?? cached.data ?? [];
  const saving = state.kind === 'saving';
  const open = todos.filter((todo) => !todo.done);
  // Open items first, then done ones; the server order is kept within each group.
  const sorted = [...open, ...todos.filter((todo) => todo.done)];
  const expanded = showsAll(instance.config, 'todos');
  // A jumped-to item past the shortened list is shown below it until the widget unmounts.
  const [peek, setPeek] = useState<number | null>(null);
  const shown = expanded ? sorted : sorted.filter((todo, index) => index < TODO_ROWS || todo.id === peek);

  // A search-palette jump scrolls the item into view and flashes it.
  const listRef = useRef<HTMLUListElement>(null);
  const jump = useJump('todo');
  const jumpFound = jump !== null && todos.some((todo) => todo.id === jump.id);
  const jumpHidden = jump !== null && !shown.some((todo) => todo.id === jump.id);
  useEffect(() => {
    if (jump === null || !jumpFound) return;
    // Rendered first, then revealed on the next run.
    if (jumpHidden) {
      setPeek(jump.id);
      return;
    }
    finishJump(jump);
    const row = listRef.current?.querySelector(`[data-todo-id="${jump.id}"]`);
    if (row) revealElement(row);
  }, [jump, jumpFound, jumpHidden]);

  /**
   * Shows optimistic at once, then runs write, which resolves the list the
   * server confirmed. Returns false when the server rejected the change.
   */
  async function commit(optimistic: Todo[], write: () => Promise<Todo[]>): Promise<boolean> {
    setPending(optimistic);
    setState({ kind: 'saving' });
    let confirmed: Todo[];
    try {
      confirmed = await write();
    } catch (err) {
      setPending(null);
      setState({ kind: 'failed', message: errorMessage(err) });
      return false;
    }
    // Until the re-fetch lands, show what the server answered (real ids, no placeholder).
    setPending(confirmed);
    const refreshed = await requestRefresh('todos');
    if (refreshed) setPending(null);
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    return true;
  }

  async function add(event: FormEvent) {
    event.preventDefault();
    const trimmed = title.trim();
    if (trimmed === '') {
      setState({ kind: 'failed', message: '할 일을 입력하세요.' });
      return;
    }
    const base = todos;
    const added = await commit([...base, { id: UNSAVED_ID, title: trimmed, done: false }], async () => [
      ...base,
      await createTodo({ title: trimmed }),
    ]);
    if (added) setTitle('');
  }

  function toggle(todo: Todo) {
    const base = todos;
    const done = !todo.done;
    void commit(
      base.map((item) => (item.id === todo.id ? { ...item, done } : item)),
      async () => {
        const updated = await updateTodo(todo.id, { done });
        return base.map((item) => (item.id === updated.id ? updated : item));
      },
    );
  }

  function remove(todo: Todo) {
    const rest = todos.filter((item) => item.id !== todo.id);
    void commit(rest, async () => {
      await deleteTodo(todo.id);
      return rest;
    });
  }

  return (
    <div className="todos-widget">
      <form className="todos-widget-form" onSubmit={add}>
        <input
          aria-label="새 할 일"
          placeholder="할 일 추가"
          value={title}
          disabled={saving}
          onChange={(event) => setTitle(event.target.value)}
        />
        <button type="submit" className="pill pill-primary" disabled={saving}>
          추가
        </button>
      </form>
      <CacheStatus cached={cached} label="할 일" />
      {pending === null && cached.data === null && cached.error === null && (
        <CardState kind="empty">아직 할 일을 가져오지 않았습니다.</CardState>
      )}
      {(pending !== null || cached.data !== null) &&
        (todos.length === 0 ? (
          <CardState kind="empty">할 일이 없습니다.</CardState>
        ) : (
          <>
            <p className="todos-widget-count">남은 일 {open.length}개</p>
            <ul ref={listRef} className="todos-widget-list" aria-label="할 일">
              {shown.map((todo) => (
                <li key={todo.id} className={todo.done ? 'todos-widget-row done' : 'todos-widget-row'} data-todo-id={todo.id}>
                  <label className="todos-widget-item">
                    <input
                      type="checkbox"
                      checked={todo.done}
                      disabled={saving}
                      onChange={() => toggle(todo)}
                    />
                    <span className="todos-widget-title">{todo.title}</span>
                  </label>
                  <button
                    type="button"
                    className="todos-widget-delete"
                    aria-label={`${todo.title} 삭제`}
                    title="삭제"
                    disabled={saving}
                    onClick={() => remove(todo)}
                  >
                    ×
                  </button>
                </li>
              ))}
            </ul>
            <ShowMore
              total={sorted.length}
              limit={TODO_ROWS}
              expanded={expanded}
              onToggle={() => onConfigChange(setShowsAll(instance.config, 'todos', !expanded))}
            />
          </>
        ))}
      {saving && <Toast>할 일을 서버에 저장하는 중입니다…</Toast>}
      <SaveMessage state={state} />
    </div>
  );
}
