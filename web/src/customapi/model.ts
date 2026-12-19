// Sources of the custom API widget (internal/customapi). The server keeps the header values; the
// page only ever sees a masked hint of each.

/** A stored request header: its name and a masked hint of the value (`••••` and at most the last 4 characters). */
export interface CustomApiHeader {
  name: string;
  hint: string;
}

/** One value the widget shows: a label and the path of the value (`a.b[0].c`; empty for the whole item). */
export interface CustomApiField {
  label: string;
  path: string;
}

/**
 * What the widget shows of the answer. With `list`, the array at that path, one row per item (at
 * most `limit`) with `fields` read from each item; without, `fields` read from the answer itself.
 */
export interface CustomApiTemplate {
  list: string;
  fields: CustomApiField[];
  limit: number;
}

/** GET /api/custom-apis item. `ttlSeconds`: how long the server serves an answer from its cache. */
export interface CustomApi {
  id: number;
  title: string;
  url: string;
  headers: CustomApiHeader[];
  template: CustomApiTemplate;
  ttlSeconds: number;
  /** Unix milliseconds of the last save. */
  updatedAt: number;
}

/** A header to save; without `value` the server keeps the value it stored under that name. */
export interface CustomApiHeaderInput {
  name: string;
  value?: string;
}

/** Body of POST /api/custom-apis and PUT /api/custom-apis/{id}. */
export interface CustomApiInput {
  title: string;
  url: string;
  headers: CustomApiHeaderInput[];
  template: CustomApiTemplate;
  ttlSeconds: number;
}

/** GET /api/custom-apis/{id}/data: the source's JSON answer as the server fetched it. */
export interface CustomApiData {
  /** Unix milliseconds of the server's fetch (older than the request while it is cached). */
  fetchedAt: number;
  data: unknown;
}
