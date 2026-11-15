import { useEffect, useState } from 'react';
import { createMemoSection, deleteMemoSection, updateMemoSection } from '../lib/api.ts';
import { caches } from '../lib/cache.ts';
import { requestRefresh } from '../lib/refresh.ts';
import type { MemoSection } from '../lib/model.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, LastUpdated } from './CacheStatus.tsx';
import { errorMessage, SaveMessage, type SaveState } from './SaveStatus.tsx';

/**
 * Runs a server write, then re-fetches the memo cache. Resolves null when
 * the write failed (nothing was saved), otherwise whether the re-fetch worked.
 */
async function writeThenRefresh(
  write: () => Promise<unknown>,
  setState: (state: SaveState) => void,
): Promise<boolean | null> {
  setState({ kind: 'saving' });
  try {
    await write();
  } catch (err) {
    setState({ kind: 'failed', message: errorMessage(err) });
    return null;
  }
  const refreshed = await requestRefresh('memo');
  setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
  return refreshed;
}

/**
 * Memo sections: add, rename, edit the text, reorder and delete. Every change
 * is a server write; only a successful write counts as saved, and unsaved
 * input stays in the editor when it fails.
 */
export function MemoWidget() {
  const cached = useCached(caches.memo);
  const [newName, setNewName] = useState('');
  const [state, setState] = useState<SaveState>({ kind: 'idle' });

  useEffect(() => {
    void requestRefresh('memo');
  }, []);

  const sections = cached.data ?? [];
  const busy = state.kind === 'saving';

  async function add() {
    const name = newName.trim();
    if (name === '') {
      setState({ kind: 'failed', message: '섹션 이름을 입력하세요.' });
      return;
    }
    const result = await writeThenRefresh(() => createMemoSection(name), setState);
    if (result !== null) setNewName('');
  }

  return (
    <div className="memo-widget">
      <CacheStatus cached={cached} />
      {cached.data === null && cached.error === null && <p>아직 메모를 가져오지 않았습니다.</p>}
      {cached.data !== null && sections.length === 0 && <p>메모 섹션이 없습니다. 아래에서 추가하세요.</p>}
      {sections.map((section, index) => (
        <SectionEditor key={section.id} section={section} index={index} count={sections.length} />
      ))}
      <form
        className="memo-add"
        onSubmit={(event) => {
          event.preventDefault();
          void add();
        }}
      >
        <input
          aria-label="새 섹션 이름"
          placeholder="새 섹션 이름"
          value={newName}
          disabled={busy}
          onChange={(event) => setNewName(event.target.value)}
        />
        <button type="submit" disabled={busy}>
          섹션 추가
        </button>
      </form>
      <SaveMessage state={state} />
      <LastUpdated cached={cached} />
    </div>
  );
}

interface Draft {
  name: string;
  body: string;
}

function SectionEditor({ section, index, count }: { section: MemoSection; index: number; count: number }) {
  const [draft, setDraft] = useState<Draft | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [confirmingDelete, setConfirmingDelete] = useState(false);

  // A draft that equals the server's copy is no longer a pending edit.
  const pending = draft !== null && (draft.name !== section.name || draft.body !== section.body) ? draft : null;
  const name = draft?.name ?? section.name;
  const body = draft?.body ?? section.body;
  const busy = state.kind === 'saving';

  function edit(change: Partial<Draft>) {
    setDraft({ name, body, ...change });
    setState({ kind: 'idle' });
  }

  async function save() {
    const trimmed = name.trim();
    if (trimmed === '') {
      setState({ kind: 'failed', message: '섹션 이름이 비어 있습니다.' });
      return;
    }
    const change: { name?: string; body?: string } = {};
    if (trimmed !== section.name) change.name = trimmed;
    if (body !== section.body) change.body = body;
    const result = await writeThenRefresh(() => updateMemoSection(section.id, change), setState);
    // Keep what was saved on screen until the refreshed copy arrives.
    if (result === true) setDraft(null);
    else if (result === false) setDraft({ name: trimmed, body });
  }

  async function move(offset: -1 | 1) {
    await writeThenRefresh(() => updateMemoSection(section.id, { position: index + offset }), setState);
  }

  async function remove() {
    setConfirmingDelete(false);
    await writeThenRefresh(() => deleteMemoSection(section.id), setState);
  }

  return (
    <section className="memo-section" aria-label={`메모 섹션 ${section.name}`}>
      <div className="memo-section-head">
        <input
          aria-label="섹션 이름"
          value={name}
          disabled={busy}
          onChange={(event) => edit({ name: event.target.value })}
        />
        <button type="button" disabled={busy || index === 0} onClick={() => void move(-1)}>
          위로
        </button>
        <button type="button" disabled={busy || index === count - 1} onClick={() => void move(1)}>
          아래로
        </button>
        {confirmingDelete ? (
          <>
            <button type="button" disabled={busy} onClick={() => void remove()}>
              삭제 확인
            </button>
            <button type="button" onClick={() => setConfirmingDelete(false)}>
              취소
            </button>
          </>
        ) : (
          <button type="button" disabled={busy} onClick={() => setConfirmingDelete(true)}>
            삭제
          </button>
        )}
      </div>
      <textarea
        aria-label={`${section.name} 내용`}
        rows={5}
        value={body}
        disabled={busy}
        onChange={(event) => edit({ body: event.target.value })}
      />
      <div className="actions">
        <button type="button" disabled={busy || pending === null} onClick={() => void save()}>
          {busy ? '저장 중…' : '저장'}
        </button>
        {pending !== null && <span>저장하지 않은 변경이 있습니다.</span>}
      </div>
      <SaveMessage state={state} />
    </section>
  );
}
