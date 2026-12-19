// The custom API widget's template: values picked from a JSON answer by path, shown as fields or as
// a list. Paths are data, never code: `a.b[0].c`, `items.-1`, empty for the whole value.
import type { CustomApiField, CustomApiTemplate } from '../customapi/model.ts';
import { isRecord } from '../lib/guards.ts';

export type PathSegment = string | number;

const SEGMENT = /([^.[\]]+)|\[(-?\d+)\]/y;

/** The segments of a path, or null when it is malformed (`a..b`, `.a`, `a[x]`). */
export function parsePath(path: string): PathSegment[] | null {
  const text = path.trim();
  const out: PathSegment[] = [];
  let pos = 0;
  while (pos < text.length) {
    if (out.length > 0) {
      if (text[pos] === '.') {
        pos += 1;
        if (pos === text.length) return null;
      } else if (text[pos] !== '[') return null;
    }
    SEGMENT.lastIndex = pos;
    const match = SEGMENT.exec(text);
    if (match === null) return null;
    out.push(match[1] ?? Number(match[2]));
    pos = SEGMENT.lastIndex;
  }
  return out;
}

const MISSING = Symbol('missing');

function step(value: unknown, segment: PathSegment): unknown {
  if (Array.isArray(value)) {
    const index = typeof segment === 'number' ? segment : /^-?\d+$/.test(segment) ? Number(segment) : Number.NaN;
    if (!Number.isInteger(index)) return MISSING;
    const at = index < 0 ? value.length + index : index;
    return at >= 0 && at < value.length ? value[at] : MISSING;
  }
  // Own keys only: a path never reaches the prototype (`__proto__`, `constructor`).
  if (isRecord(value) && Object.hasOwn(value, String(segment))) return value[String(segment)];
  return MISSING;
}

/** The value at path, or undefined when the path is malformed or leads nowhere. */
export function pick(value: unknown, path: string): unknown {
  const segments = parsePath(path);
  if (segments === null) return undefined;
  let current: unknown = value;
  for (const segment of segments) {
    current = step(current, segment);
    if (current === MISSING) return undefined;
  }
  return current;
}

const NUMBER = new Intl.NumberFormat('ko-KR', { maximumFractionDigits: 6 });
const MAX_TEXT = 300;

/** Text of a picked value: numbers grouped, objects as compact JSON (cut at 300 characters), missing as —. */
export function formatValue(value: unknown): string {
  if (value === undefined) return '—';
  if (typeof value === 'string') return value;
  if (typeof value === 'number') return NUMBER.format(value);
  if (typeof value === 'boolean' || value === null) return String(value);
  const text = JSON.stringify(value);
  return text.length > MAX_TEXT ? `${text.slice(0, MAX_TEXT)}…` : text;
}

/** An http(s) URL value, shown as a link; anything else (javascript:, data:) is plain text. */
export function linkOf(value: unknown): string | null {
  if (typeof value !== 'string' || !/^https?:\/\//i.test(value)) return null;
  try {
    const url = new URL(value);
    return url.protocol === 'http:' || url.protocol === 'https:' ? url.href : null;
  } catch {
    return null;
  }
}

export interface Cell {
  label: string;
  text: string;
  href: string | null;
}

export type Rendered =
  | { kind: 'fields'; cells: Cell[] }
  | { kind: 'list'; rows: Cell[][]; total: number }
  | { kind: 'raw'; text: string }
  | { kind: 'error'; message: string };

function cell(label: string, value: unknown): Cell {
  return { label, text: formatValue(value), href: linkOf(value) };
}

function cellsOf(value: unknown, fields: readonly CustomApiField[]): Cell[] {
  if (fields.length === 0) return [cell('', value)];
  return fields.map((field) => cell(field.label, pick(value, field.path)));
}

const RAW_MAX = 2000;

/** What the widget shows of data under template. Without list or fields the answer is shown as JSON, to find paths. */
export function renderTemplate(template: CustomApiTemplate, data: unknown): Rendered {
  for (const path of [template.list, ...template.fields.map((field) => field.path)]) {
    if (parsePath(path) === null) return { kind: 'error', message: `경로 '${path}'의 형식이 올바르지 않습니다.` };
  }
  if (template.list.trim() !== '') {
    const items = pick(data, template.list);
    if (!Array.isArray(items)) return { kind: 'error', message: `목록 경로 '${template.list}'가 배열을 가리키지 않습니다.` };
    return { kind: 'list', rows: items.slice(0, template.limit).map((item) => cellsOf(item, template.fields)), total: items.length };
  }
  if (template.fields.length > 0) return { kind: 'fields', cells: cellsOf(data, template.fields) };
  const text = JSON.stringify(data, null, 2) ?? 'null';
  return { kind: 'raw', text: text.length > RAW_MAX ? `${text.slice(0, RAW_MAX)}…` : text };
}

/** Fields as the editor shows them: one per line, `label = path`, or the path alone when there is no label. */
export function formatFieldLines(fields: readonly CustomApiField[]): string {
  return fields.map((field) => (field.label === '' ? field.path : `${field.label} = ${field.path}`)).join('\n');
}

/** Parses the editor's field lines; blank lines are skipped. Returns an error message for a malformed path. */
export function parseFieldLines(text: string): CustomApiField[] | { error: string } {
  const fields: CustomApiField[] = [];
  for (const line of text.split('\n')) {
    if (line.trim() === '') continue;
    const at = line.indexOf('=');
    const field = at < 0 ? { label: '', path: line.trim() } : { label: line.slice(0, at).trim(), path: line.slice(at + 1).trim() };
    if (parsePath(field.path) === null) return { error: `경로 '${field.path}'의 형식이 올바르지 않습니다.` };
    fields.push(field);
  }
  return fields;
}
