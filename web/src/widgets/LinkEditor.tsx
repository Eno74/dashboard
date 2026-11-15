import { useEffect, useState } from 'react';
import { putLinks } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { validateLinks } from '../lib/links.ts';
import { requestRefresh } from '../lib/refresh.ts';
import type { Link } from '../lib/model.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus } from './CacheStatus.tsx';
import { errorMessage, SaveMessage, type SaveState } from './SaveStatus.tsx';

interface Row extends Link {
  /** Local React key only; never sent to the server. */
  key: string;
}

let nextKey = 0;

/**
 * Edits the shared link list. The list on screen is the draft once the user
 * changed something, otherwise the cache. Only a successful PUT counts as
 * saved; on failure the draft stays and the error is shown.
 */
export function LinkEditor() {
  const cached = useCached(caches.links);
  const [draft, setDraft] = useState<Row[] | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });

  useEffect(() => {
    void requestRefresh('links');
  }, []);

  const rows = draft ?? (cached.data ?? []).map((link, i) => ({ ...link, key: `c${i}` }));
  const saving = state.kind === 'saving';

  function edit(next: Row[]) {
    setDraft(next);
    setState({ kind: 'idle' });
  }

  function update(index: number, change: Partial<Link>) {
    edit(rows.map((row, i) => (i === index ? { ...row, ...change } : row)));
  }

  function move(index: number, offset: -1 | 1) {
    const target = index + offset;
    const next = [...rows];
    const [moved] = next.splice(index, 1);
    if (moved === undefined) return;
    next.splice(target, 0, moved);
    edit(next);
  }

  async function save() {
    const checked = validateLinks(rows);
    if ('error' in checked) {
      setState({ kind: 'failed', message: checked.error });
      return;
    }
    setState({ kind: 'saving' });
    try {
      await putLinks(checked.links);
    } catch (err) {
      setState({ kind: 'failed', message: errorMessage(err) });
      return;
    }
    // The server has the list now; show what was saved while re-fetching.
    setDraft(checked.links.map((link, i) => ({ ...link, key: rows[i]?.key ?? `s${i}` })));
    const refreshed = await requestRefresh('links');
    if (refreshed) setDraft(null);
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
  }

  return (
    <section className="link-editor" aria-label="링크 편집">
      <CacheStatus cached={cached} />
      <ul>
        {rows.map((row, index) => (
          <li key={row.key}>
            <input
              aria-label={`${index + 1}번째 링크 이름`}
              value={row.title}
              disabled={saving}
              onChange={(event) => update(index, { title: event.target.value })}
            />
            <input
              aria-label={`${index + 1}번째 링크 주소`}
              type="url"
              value={row.url}
              disabled={saving}
              onChange={(event) => update(index, { url: event.target.value })}
            />
            <button type="button" disabled={saving || index === 0} onClick={() => move(index, -1)}>
              위로
            </button>
            <button type="button" disabled={saving || index === rows.length - 1} onClick={() => move(index, 1)}>
              아래로
            </button>
            <button type="button" disabled={saving} onClick={() => edit(rows.filter((_, i) => i !== index))}>
              삭제
            </button>
          </li>
        ))}
      </ul>
      <div className="actions">
        <button
          type="button"
          disabled={saving}
          onClick={() => edit([...rows, { title: '', url: '', key: `n${nextKey++}` }])}
        >
          링크 추가
        </button>
        <button type="button" disabled={saving || draft === null} onClick={save}>
          {saving ? '저장 중…' : '저장'}
        </button>
      </div>
      <SaveMessage state={state} />
    </section>
  );
}
