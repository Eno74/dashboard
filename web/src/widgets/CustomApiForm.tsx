import { type FormEvent, useState } from 'react';
import type { CustomApi, CustomApiHeaderInput, CustomApiInput } from '../customapi/model.ts';
import { formatFieldLines, parseFieldLines, parsePath } from './customApiTemplate.ts';

interface HeaderDraft {
  key: number;
  name: string;
  value: string;
  /** Name and masked hint of the stored header this row edits; null for a new row. */
  stored: { name: string; hint: string } | null;
}

interface Draft {
  /** Origin of the saved URL; stored header values are kept only while the URL stays on it. */
  savedOrigin: string | null;
  title: string;
  url: string;
  headers: HeaderDraft[];
  list: string;
  fields: string;
  limit: string;
  ttl: string;
}

let nextKey = 0;

function draftOf(api: CustomApi | null): Draft {
  return {
    savedOrigin: api === null ? null : originOf(api.url),
    title: api?.title ?? '',
    url: api?.url ?? '',
    headers: (api?.headers ?? []).map((h) => ({ key: nextKey++, name: h.name, value: '', stored: { name: h.name, hint: h.hint } })),
    list: api?.template.list ?? '',
    fields: formatFieldLines(api?.template.fields ?? []),
    limit: String(api?.template.limit ?? 10),
    ttl: String(api?.ttlSeconds ?? 300),
  };
}

function originOf(url: string): string | null {
  try {
    return new URL(url).origin;
  } catch {
    return null;
  }
}

function inRange(text: string, low: number, high: number): number | null {
  const n = Number(text);
  return Number.isInteger(n) && n >= low && n <= high ? n : null;
}

/** The input to save, or the first problem in the form. An empty value keeps the stored value of an unrenamed header. */
function toInput(draft: Draft): CustomApiInput | { error: string } {
  const title = draft.title.trim();
  if (title === '') return { error: '이름을 입력하세요.' };
  let url: URL;
  try {
    url = new URL(draft.url.trim());
  } catch {
    return { error: '주소가 올바르지 않습니다.' };
  }
  if (url.protocol !== 'http:' && url.protocol !== 'https:') return { error: '주소는 http 또는 https여야 합니다.' };
  if (url.username !== '' || url.password !== '') return { error: '주소에 계정 정보를 넣지 말고 헤더에 넣으세요.' };
  const headers: CustomApiHeaderInput[] = [];
  const sameOrigin = draft.savedOrigin !== null && draft.savedOrigin === url.origin;
  for (const row of draft.headers) {
    const name = row.name.trim();
    if (name === '' && row.value === '') continue;
    if (name === '') return { error: '헤더 이름을 입력하세요.' };
    if (row.value !== '') headers.push({ name, value: row.value });
    else if (row.stored !== null && row.stored.name.toLowerCase() === name.toLowerCase()) {
      // The server sends a stored value only to the host it was saved for.
      if (!sameOrigin) return { error: `주소의 호스트가 바뀌었습니다. 헤더 ${name}의 값을 다시 입력하세요.` };
      headers.push({ name });
    } else return { error: `헤더 ${name}의 값을 입력하세요.` };
  }
  if (parsePath(draft.list) === null) return { error: '목록 경로의 형식이 올바르지 않습니다.' };
  const fields = parseFieldLines(draft.fields);
  if ('error' in fields) return fields;
  const limit = inRange(draft.limit, 1, 50);
  if (limit === null) return { error: '표시 개수는 1~50이어야 합니다.' };
  const ttlSeconds = inRange(draft.ttl, 30, 86400);
  if (ttlSeconds === null) return { error: '갱신 간격은 30~86400초여야 합니다.' };
  return { title, url: url.href, headers, template: { list: draft.list.trim(), fields, limit }, ttlSeconds };
}

interface Props {
  /** The source to edit; null for a new one. */
  api: CustomApi | null;
  busy: boolean;
  onSave: (input: CustomApiInput) => Promise<boolean>;
  onInvalid: (message: string) => void;
  onCancel: () => void;
  onDelete?: () => void;
}

/** Editor of one custom API source. Stored header values are never shown; leaving one empty keeps it. */
export function CustomApiForm({ api, busy, onSave, onInvalid, onCancel, onDelete }: Props) {
  const [draft, setDraft] = useState(() => draftOf(api));
  const set = (change: Partial<Draft>) => setDraft((current) => ({ ...current, ...change }));
  const setHeader = (key: number, change: Partial<HeaderDraft>) =>
    set({ headers: draft.headers.map((row) => (row.key === key ? { ...row, ...change } : row)) });

  function submit(event: FormEvent) {
    event.preventDefault();
    const input = toInput(draft);
    if ('error' in input) {
      onInvalid(input.error);
      return;
    }
    void onSave(input);
  }

  return (
    <form className="custom-api-widget-form" onSubmit={submit}>
      <label>
        이름
        <input value={draft.title} maxLength={80} required onChange={(e) => set({ title: e.target.value })} />
      </label>
      <label>
        주소 (서버가 GET으로 가져오는 JSON, tailnet 주소 가능)
        <input
          type="url"
          value={draft.url}
          maxLength={2048}
          required
          placeholder="https://api.example.com/v1/items"
          onChange={(e) => set({ url: e.target.value })}
        />
      </label>
      <fieldset className="custom-api-widget-headers">
        <legend>헤더 (값은 서버에만 저장되고 다시 보이지 않습니다)</legend>
        {draft.headers.map((row) => (
          <div key={row.key} className="custom-api-widget-header">
            <input
              aria-label="헤더 이름"
              placeholder="Authorization"
              value={row.name}
              maxLength={64}
              onChange={(e) => setHeader(row.key, { name: e.target.value })}
            />
            <input
              type="password"
              aria-label="헤더 값"
              autoComplete="off"
              placeholder={row.stored === null ? '값' : `저장됨 ${row.stored.hint} (비우면 유지)`}
              value={row.value}
              maxLength={4096}
              onChange={(e) => setHeader(row.key, { value: e.target.value })}
            />
            <button
              type="button"
              className="pill pill-quiet"
              aria-label="헤더 삭제"
              onClick={() => set({ headers: draft.headers.filter((h) => h.key !== row.key) })}
            >
              ×
            </button>
          </div>
        ))}
        {draft.headers.length < 16 && (
          <button
            type="button"
            className="pill pill-quiet"
            onClick={() => set({ headers: [...draft.headers, { key: nextKey++, name: '', value: '', stored: null }] })}
          >
            헤더 추가
          </button>
        )}
      </fieldset>
      <label>
        목록 경로 (비우면 응답 자체에서 항목을 고릅니다)
        <input value={draft.list} maxLength={200} placeholder="data.items" onChange={(e) => set({ list: e.target.value })} />
      </label>
      <label>
        항목 (한 줄에 하나, 라벨 = 경로. 비우면 응답을 그대로 보여 줍니다)
        <textarea
          rows={4}
          value={draft.fields}
          placeholder={'name\n가격 = quote.price\n링크 = links[0].url'}
          onChange={(e) => set({ fields: e.target.value })}
        />
      </label>
      <div className="custom-api-widget-numbers">
        <label>
          표시 개수
          <input type="number" min={1} max={50} value={draft.limit} onChange={(e) => set({ limit: e.target.value })} />
        </label>
        <label>
          갱신 간격(초)
          <input type="number" min={30} max={86400} value={draft.ttl} onChange={(e) => set({ ttl: e.target.value })} />
        </label>
      </div>
      <div className="actions">
        <button type="submit" className="pill pill-primary" disabled={busy}>
          저장
        </button>
        <button type="button" className="pill pill-quiet" disabled={busy} onClick={onCancel}>
          취소
        </button>
        {onDelete !== undefined && (
          <button type="button" className="pill pill-danger" disabled={busy} onClick={onDelete}>
            삭제
          </button>
        )}
      </div>
    </form>
  );
}
