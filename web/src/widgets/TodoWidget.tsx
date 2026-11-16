import { type FormEvent, useEffect, useState } from 'react';
import { createTodo, deleteTodo, updateTodo } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import type { Todo } from '../lib/model.ts';
import { requestRefresh } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated } from './CacheStatus.tsx';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';

/** Id of an item shown before the server assigned one; never sent to the server. */
const UNSAVED_ID = -1;

/**
 * Shared to-do list. Every change is one server write shown on screen first;
 * a rejected write puts the server list back, and only an accepted one counts as saved.
 */
export function TodoWidget() {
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
  const shown = [...open, ...todos.filter((todo) => todo.done)];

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
        <p className="todos-widget-empty">아직 할 일을 가져오지 않았습니다.</p>
      )}
      {(pending !== null || cached.data !== null) &&
        (todos.length === 0 ? (
          <p className="todos-widget-empty">할 일이 없습니다.</p>
        ) : (
          <>
            <p className="todos-widget-count">남은 일 {open.length}개</p>
            <ul className="todos-widget-list" aria-label="할 일">
              {shown.map((todo) => (
                <li key={todo.id} className={todo.done ? 'todos-widget-row done' : 'todos-widget-row'}>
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
          </>
        ))}
      {saving && <Toast>할 일을 서버에 저장하는 중입니다…</Toast>}
      <SaveMessage state={state} />
      <LastUpdated cached={cached} />
    </div>
  );
}
