// Requests for the custom API widget's sources (/api/custom-apis). The server fetches each source,
// so its header values never reach the page; a failed fetch comes back as 502 with a reason word.
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request, ServerError } from '../lib/api.ts';
import { isNum, isRecord } from '../lib/guards.ts';
import type { CustomApi, CustomApiData, CustomApiField, CustomApiHeader, CustomApiInput, CustomApiTemplate } from './model.ts';

function isHeader(v: unknown): v is CustomApiHeader {
  return isRecord(v) && typeof v.name === 'string' && typeof v.hint === 'string';
}

function isField(v: unknown): v is CustomApiField {
  return isRecord(v) && typeof v.label === 'string' && typeof v.path === 'string';
}

function isTemplate(v: unknown): v is CustomApiTemplate {
  return isRecord(v) && typeof v.list === 'string' && Array.isArray(v.fields) && v.fields.every(isField) && isNum(v.limit);
}

export function isCustomApi(v: unknown): v is CustomApi {
  return isRecord(v) && Number.isInteger(v.id) && typeof v.title === 'string' && typeof v.url === 'string' &&
    Array.isArray(v.headers) && v.headers.every(isHeader) && isTemplate(v.template) && isNum(v.ttlSeconds) &&
    isNum(v.updatedAt);
}

/** Also guards the cached copy. */
export function isCustomApiList(v: unknown): v is CustomApi[] {
  return Array.isArray(v) && v.every(isCustomApi);
}

export function isCustomApiData(v: unknown): v is CustomApiData {
  return isRecord(v) && isNum(v.fetchedAt) && 'data' in v;
}

function copy(api: CustomApi): CustomApi {
  return {
    id: api.id,
    title: api.title,
    url: api.url,
    headers: api.headers.map(({ name, hint }) => ({ name, hint })),
    template: {
      list: api.template.list,
      fields: api.template.fields.map(({ label, path }) => ({ label, path })),
      limit: api.template.limit,
    },
    ttlSeconds: api.ttlSeconds,
    updatedAt: api.updatedAt,
  };
}

export async function getCustomApis(): Promise<CustomApi[]> {
  const body = await readJson(await request('/api/custom-apis', { headers: JSON_HEADERS }));
  if (!isCustomApiList(body)) throw new Error(BAD_SHAPE);
  return body.map(copy);
}

const SAVE_ERRORS: Readonly<Record<number, string>> = {
  400: '입력이 올바르지 않습니다. 주소(http·https, 계정 정보 없이), 헤더 이름, 갱신 간격(30초~1일)과 개수(1~50)를 확인하세요.',
  404: '이 API 설정이 서버에 없습니다.',
};

async function save(path: string, method: 'POST' | 'PUT', input: CustomApiInput): Promise<CustomApi> {
  let response: Response;
  try {
    response = await request(path, { method, headers: JSON_BODY_HEADERS, body: JSON.stringify(input) });
  } catch (error) {
    const message = error instanceof ServerError ? SAVE_ERRORS[error.status] : undefined;
    throw message === undefined ? error : new Error(message);
  }
  const body = await readJson(response);
  if (!isCustomApi(body)) throw new Error(BAD_SHAPE);
  return copy(body);
}

export function createCustomApi(input: CustomApiInput): Promise<CustomApi> {
  return save('/api/custom-apis', 'POST', input);
}

export function updateCustomApi(id: number, input: CustomApiInput): Promise<CustomApi> {
  return save(`/api/custom-apis/${id}`, 'PUT', input);
}

export async function deleteCustomApi(id: number): Promise<void> {
  await request(`/api/custom-apis/${id}`, { method: 'DELETE' });
}

const REASONS: Readonly<Record<string, string>> = {
  timeout: '응답이 10초 안에 오지 않았습니다.',
  dns: '주소의 호스트를 찾지 못했습니다.',
  refused: '연결이 거부되었습니다.',
  tls: 'TLS 인증서를 확인하지 못했습니다.',
  network: '연결하지 못했습니다.',
  redirect: '다른 호스트로 리디렉션되어 따라가지 않았습니다.',
  'too-large': '응답이 1MB보다 큽니다.',
  'not-json': '응답이 JSON이 아닙니다.',
};

/** Text for a failed fetch of a source; `reason` is the server's X-Dashboard-Reason word. */
export function customApiFailure(status: number, reason: string | null): string | undefined {
  if (status === 404) return '이 API 설정이 서버에 없습니다.';
  if (status === 429) return '요청이 많아 잠시 뒤에 다시 가져옵니다.';
  if (status !== 502 || reason === null) return undefined;
  const code = /^status-(\d{3})$/.exec(reason)?.[1];
  const text = code !== undefined ? `API가 HTTP ${code}을(를) 반환했습니다.` : REASONS[reason];
  return text;
}

export async function getCustomApiData(id: number): Promise<CustomApiData> {
  let response: Response;
  try {
    response = await request(`/api/custom-apis/${id}/data`, { headers: JSON_HEADERS });
  } catch (error) {
    const message = error instanceof ServerError ? customApiFailure(error.status, error.reason) : undefined;
    throw message === undefined ? error : new Error(message);
  }
  const body = await readJson(response);
  if (!isCustomApiData(body)) throw new Error(BAD_SHAPE);
  return { fetchedAt: body.fetchedAt, data: body.data };
}
