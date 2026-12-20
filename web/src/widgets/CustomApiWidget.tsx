import { type ReactNode, useEffect, useState } from 'react';
import { createPortal } from 'react-dom';
import { createCustomApi, deleteCustomApi, updateCustomApi } from '../customapi/api.ts';
import type { CustomApiInput } from '../customapi/model.ts';
import { caches, getCustomApiDataCache, removeCustomApiDataCache } from '../lib/cache.ts';
import { requestRefresh, trackRefreshTarget } from '../lib/refresh.ts';
import { useCached } from '../lib/useCached.ts';
import { CacheStatus, formatTime } from './CacheStatus.tsx';
import { CardState } from './Card.tsx';
import { CustomApiForm } from './CustomApiForm.tsx';
import { type Cell, renderTemplate } from './customApiTemplate.ts';
import { errorMessage, SaveMessage, type SaveState, Toast } from './SaveStatus.tsx';
import type { WidgetProps } from './types.ts';

function apiIdOf(config: Record<string, unknown>): number | null {
  const id = config.apiId;
  return typeof id === 'number' && Number.isInteger(id) && id > 0 ? id : null;
}

function CellText({ cell }: { cell: Cell }) {
  return cell.href === null ? (
    cell.text
  ) : (
    <a href={cell.href} target="_blank" rel="noopener noreferrer">
      {cell.text}
    </a>
  );
}

/** The source's answer under its template; values are text and http(s) links, never markup. */
function Answer({ apiId }: { apiId: number }) {
  const sources = useCached(caches.customApis);
  const cached = useCached(getCustomApiDataCache(apiId));
  const api = sources.data?.find((source) => source.id === apiId);

  useEffect(() => {
    const stop = trackRefreshTarget('customApiData', { customApiId: apiId });
    void requestRefresh('customApiData', { customApiId: apiId });
    return stop;
  }, [apiId]);

  if (api === undefined) return null;
  const answer = cached.data;
  const rendered = answer === null ? null : renderTemplate(api.template, answer.data);
  return (
    <>
      <CacheStatus cached={cached} label="API 자료" />
      {answer === null && cached.error === null && <CardState kind="loading">응답을 가져오는 중입니다…</CardState>}
      {rendered?.kind === 'error' && <CardState kind="error">{rendered.message}</CardState>}
      {rendered?.kind === 'raw' && <pre className="custom-api-widget-raw">{rendered.text}</pre>}
      {rendered?.kind === 'fields' && (
        <dl className="custom-api-widget-fields">
          {rendered.cells.map((cell, index) => (
            // biome-ignore lint/suspicious/noArrayIndexKey: fields are fixed by the template
            <div key={index}>
              <dt>{cell.label}</dt>
              <dd><CellText cell={cell} /></dd>
            </div>
          ))}
        </dl>
      )}
      {rendered?.kind === 'list' && (
        rendered.rows.length === 0 ? (
          <CardState kind="empty">목록이 비어 있습니다.</CardState>
        ) : (
          <ul className="custom-api-widget-list">
            {rendered.rows.map((row, index) => {
              const [first, ...rest] = row;
              return (
                // biome-ignore lint/suspicious/noArrayIndexKey: items carry no id of their own
                <li key={index} className="custom-api-widget-row">
                  {first !== undefined && (
                    <span className="custom-api-widget-primary">
                      {first.label !== '' && <span className="custom-api-widget-label">{first.label}</span>}
                      <CellText cell={first} />
                    </span>
                  )}
                  {rest.map((cell, at) => (
                    // biome-ignore lint/suspicious/noArrayIndexKey: fields are fixed by the template
                    <span key={at} className="custom-api-widget-meta">
                      {cell.label !== '' && <span className="custom-api-widget-label">{cell.label}</span>}
                      <CellText cell={cell} />
                    </span>
                  ))}
                </li>
              );
            })}
          </ul>
        )
      )}
      {answer !== null && (
        <p className="custom-api-widget-age">
          {rendered?.kind === 'list' && rendered.total > rendered.rows.length && `${rendered.total}개 중 ${rendered.rows.length}개 · `}
          {formatTime(answer.fetchedAt)}에 가져옴
        </p>
      )}
    </>
  );
}

/**
 * A JSON API the account picked, fetched by the server with headers it keeps, shown through a
 * template of paths. config.apiId names the source (CustomApi.id).
 */
export function CustomApiWidget({ instance, onConfigChange, headerActionsTarget }: WidgetProps) {
  const apiId = apiIdOf(instance.config);
  const sources = useCached(caches.customApis);
  const api = apiId === null ? undefined : sources.data?.find((source) => source.id === apiId);
  const [editing, setEditing] = useState<'new' | 'edit' | null>(null);
  const [state, setState] = useState<SaveState>({ kind: 'idle' });
  const [picked, setPicked] = useState('');
  const saving = state.kind === 'saving';

  useEffect(() => {
    const stop = trackRefreshTarget('customApis', {});
    void requestRefresh('customApis');
    return stop;
  }, []);

  async function save(input: CustomApiInput): Promise<boolean> {
    setState({ kind: 'saving' });
    let saved: number;
    try {
      saved = (editing === 'edit' && api !== undefined ? await updateCustomApi(api.id, input) : await createCustomApi(input)).id;
    } catch (err) {
      setState({ kind: 'failed', message: errorMessage(err) });
      return false;
    }
    const refreshed = await requestRefresh('customApis');
    if (saved !== apiId) onConfigChange({ ...instance.config, apiId: saved });
    else void requestRefresh('customApiData', { customApiId: saved });
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    setEditing(null);
    return true;
  }

  async function remove() {
    if (api === undefined) return;
    setState({ kind: 'saving' });
    try {
      await deleteCustomApi(api.id);
    } catch (err) {
      setState({ kind: 'failed', message: errorMessage(err) });
      return;
    }
    removeCustomApiDataCache(api.id);
    const refreshed = await requestRefresh('customApis');
    onConfigChange(Object.fromEntries(Object.entries(instance.config).filter(([key]) => key !== 'apiId')));
    setState({ kind: refreshed ? 'saved' : 'saved-not-refreshed' });
    setEditing(null);
  }

  const editButton = api !== undefined && editing === null && (
    <button type="button" className="pill pill-quiet" onClick={() => setEditing('edit')}>
      편집
    </button>
  );
  const others = sources.data ?? [];

  let body: ReactNode;
  if (editing !== null) {
    body = (
      <CustomApiForm
        key={editing === 'edit' ? `edit:${api?.id}:${api?.updatedAt}` : 'new'}
        api={editing === 'edit' ? (api ?? null) : null}
        busy={saving}
        onSave={save}
        onInvalid={(message) => setState({ kind: 'failed', message })}
        onCancel={() => setEditing(null)}
        onDelete={editing === 'edit' ? () => void remove() : undefined}
      />
    );
  } else if (api !== undefined) {
    body = <Answer apiId={api.id} />;
  } else if (sources.data === null) {
    body = sources.error === null && <CardState kind="loading">API 목록을 가져오는 중입니다…</CardState>;
  } else {
    body = (
      <div className="custom-api-widget-setup">
        {apiId !== null && <CardState kind="empty">이 위젯의 API 설정이 서버에 없습니다. 다른 API를 고르거나 새로 만드세요.</CardState>}
        {apiId === null && others.length === 0 && (
          <CardState kind="empty">JSON을 돌려주는 주소를 넣으면 서버가 대신 가져와 고른 값만 보여 줍니다.</CardState>
        )}
        {others.length > 0 && (
          <form
            className="custom-api-widget-pick"
            onSubmit={(event) => {
              event.preventDefault();
              const id = Number(picked || others[0]?.id);
              setPicked('');
              if (Number.isInteger(id) && id > 0) onConfigChange({ ...instance.config, apiId: id });
            }}
          >
            <select className="pill pill-select" aria-label="저장된 API" value={picked || String(others[0]?.id)} onChange={(e) => setPicked(e.target.value)}>
              {others.map((source) => (
                <option key={source.id} value={source.id}>
                  {source.title}
                </option>
              ))}
            </select>
            <button type="submit" className="pill pill-primary">
              보이기
            </button>
          </form>
        )}
        <div className="actions">
          <button type="button" className="pill pill-quiet" onClick={() => setEditing('new')}>
            새 API 추가
          </button>
        </div>
      </div>
    );
  }

  return (
    <div className="custom-api-widget">
      {editButton && (headerActionsTarget ? createPortal(editButton, headerActionsTarget) : editButton)}
      <CacheStatus cached={sources} label="API 목록 자료" />
      {api !== undefined && editing === null && <p className="custom-api-widget-title">{api.title}</p>}
      {body}
      {saving && <Toast>서버에 저장하는 중입니다…</Toast>}
      <SaveMessage state={state} />
    </div>
  );
}
