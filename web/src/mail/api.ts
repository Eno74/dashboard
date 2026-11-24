// Mail requests (/api/mail/...) on the shared request helpers of lib/api.ts. Errors carry only a fixed
// description; the response body is never read into an error or a log.
import { BAD_SHAPE, JSON_BODY_HEADERS, JSON_HEADERS, readJson, request, ServerError } from '../lib/api.ts';
import { isRecord } from '../lib/guards.ts';
import type { GmailAccount, ImapMailRequest, MailBody, MailBox, MailImage, MailMessage } from './model.ts';

export const MAIL_NOT_CONNECTED = '메일 계정이 연결되지 않았습니다. 다시 연결하세요.';
export const MAIL_LOGIN_FAILED = '메일 서버가 로그인을 거부했습니다. 아이디와 앱 비밀번호를 확인하세요.';
export const MICROSOFT_MAIL_NOT_CONFIGURED = '서버에 Microsoft 메일 연동이 설정되지 않았습니다.';
const MAIL_REQUEST_INVALID = '메일 서버 주소나 계정 정보가 올바르지 않습니다.';
const MAIL_TOO_MANY_REQUESTS = '메일 조회 요청이 너무 많습니다. 잠시 후 다시 시도하세요.';
const MAIL_MESSAGE_GONE = '메일을 찾을 수 없습니다. 목록을 새로 고치세요.';
/** A Gmail connected with the older metadata-only consent can list mail but not read bodies. */
export const MAIL_BODY_NEEDS_RECONNECT = '이 Gmail은 본문을 읽을 권한 없이 연결되어 있습니다. \'Gmail 다시 연결\'을 눌러 같은 계정으로 다시 동의하세요.';
// Bodies with inline images, and IMAP logins, take longer than other reads.
const MAIL_BODY_TIMEOUT_MS = 30_000;
const MAIL_IMAGE_TYPES: readonly unknown[] = [
  'image/png', 'image/jpeg', 'image/gif', 'image/webp', 'image/avif', 'image/bmp',
] satisfies MailImage['contentType'][];

/** Starts the Microsoft consent; the server redirects back to `/?mail=...&provider=microsoft#/mail`. */
export const MICROSOFT_MAIL_CONNECT_URL = '/api/mail/microsoft/connect';
/** Starts the Gmail-only Google consent; the server redirects back to `/?mail=...&provider=gmail#/mail`. */
export const GMAIL_CONNECT_URL = '/api/mail/gmail/connect';
/** `GmailAccount.id`: the Google account id (`sub`). */
export const GMAIL_ID_PATTERN = /^[0-9]{1,64}$/;

function isMailMessage(v: unknown): v is MailMessage {
  return isRecord(v) && typeof v.id === 'string' && typeof v.from === 'string' && typeof v.fromAddress === 'string' &&
    typeof v.subject === 'string' && typeof v.preview === 'string' && (v.date === null || typeof v.date === 'string') &&
    typeof v.unread === 'boolean' && typeof v.url === 'string' && (v.url === '' || v.url.startsWith('https://'));
}

/** Also guards the stored mail caches, after `getMailCache` fills fields older caches lack. */
export function isMailBox(v: unknown): v is MailBox {
  return isRecord(v) &&
    (v.unread === null || (typeof v.unread === 'number' && Number.isInteger(v.unread) && v.unread >= 0)) &&
    Array.isArray(v.messages) && v.messages.every(isMailMessage);
}

/** Copies only the known fields; a link that is not https is dropped so it can never open another scheme. */
function toMailBox({ unread, messages }: MailBox): MailBox {
  return {
    unread,
    messages: messages.map(({ id, from, fromAddress, subject, preview, date, unread: isUnread, url }) =>
      ({ id, from, fromAddress, subject, preview, date, unread: isUnread, url: url.startsWith('https://') ? url : '' })),
  };
}

/** request() with the mail statuses turned into fixed messages; the body is never read into an error. */
async function readMail<T>(
  path: string, init: RequestInit, errors: Readonly<Record<number, string>>, guard: (v: unknown) => v is T, copy: (v: T) => T,
): Promise<T> {
  let response: Response;
  try {
    response = await request(path, init);
  } catch (error) {
    const message = error instanceof ServerError ? errors[error.status] : undefined;
    if (message !== undefined) throw new Error(message);
    throw error;
  }
  const body = await readJson(response);
  if (!guard(body)) throw new Error(BAD_SHAPE);
  return copy(body);
}

function readMailBox(path: string, init: RequestInit, errors: Readonly<Record<number, string>>): Promise<MailBox> {
  return readMail(path, init, errors, isMailBox, toMailBox);
}

function isMailImage(v: unknown): v is MailImage {
  return isRecord(v) && typeof v.contentId === 'string' && MAIL_IMAGE_TYPES.includes(v.contentType) &&
    typeof v.data === 'string';
}

function isMailBody(v: unknown): v is MailBody {
  return isRecord(v) && (v.contentType === 'text' || v.contentType === 'html') && typeof v.content === 'string' &&
    Array.isArray(v.images) && v.images.every(isMailImage);
}

function readMailBody(path: string, init: RequestInit, errors: Readonly<Record<number, string>>): Promise<MailBody> {
  return readMail(path, { ...init, signal: AbortSignal.timeout(MAIL_BODY_TIMEOUT_MS) }, errors, isMailBody,
    ({ contentType, content, images }) => ({
      contentType, content, images: images.map(({ contentId, contentType: type, data }) => ({ contentId, contentType: type, data })),
    }));
}

/** GET /api/mail/gmail/{id}/messages/{messageId}: 403 when the consent is gone or cannot read bodies (older gmail.metadata). */
export function getGmailMessage(id: string, messageId: string): Promise<MailBody> {
  return readMailBody(`/api/mail/gmail/${encodeURIComponent(id)}/messages/${encodeURIComponent(messageId)}`,
    { headers: JSON_HEADERS }, { 403: MAIL_BODY_NEEDS_RECONNECT, 404: MAIL_NOT_CONNECTED });
}

/** GET /api/mail/microsoft/messages/{messageId}. */
export function getMicrosoftMessage(messageId: string): Promise<MailBody> {
  return readMailBody(`/api/mail/microsoft/messages/${encodeURIComponent(messageId)}`, { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 503: MICROSOFT_MAIL_NOT_CONFIGURED });
}

/** POST /api/mail/imap/messages/{uid}: the password travels only in this request body, as for the inbox. */
export function postImapMessage({ host, username, password }: ImapMailRequest, uid: string): Promise<MailBody> {
  return readMailBody(`/api/mail/imap/messages/${encodeURIComponent(uid)}`, {
    method: 'POST',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify({ host, username, password }),
  }, { 400: MAIL_REQUEST_INVALID, 403: MAIL_LOGIN_FAILED, 404: MAIL_MESSAGE_GONE, 429: MAIL_TOO_MANY_REQUESTS });
}

/** Path of the server's remote-image fetcher (`GET /api/mail/image?url=`); the mail frame may load images only from it. */
export const MAIL_IMAGE_PATH = '/api/mail/image';

function isGmailAccount(v: unknown): v is GmailAccount {
  return isRecord(v) && typeof v.id === 'string' && GMAIL_ID_PATTERN.test(v.id) && typeof v.email === 'string';
}

/** GET /api/mail/gmail: the Gmail accounts connected to this dashboard account, in connection order. */
export async function getGmailAccounts(): Promise<GmailAccount[]> {
  const response = await request('/api/mail/gmail', { headers: JSON_HEADERS });
  const body = await readJson(response);
  if (!Array.isArray(body) || !body.every(isGmailAccount)) throw new Error(BAD_SHAPE);
  return body.map(({ id, email }) => ({ id, email }));
}

/** GET /api/mail/gmail/{id}/inbox: 403 when the consent is gone, 404 when the server no longer has this Gmail. */
export function getGmailInbox(id: string): Promise<MailBox> {
  return readMailBox(`/api/mail/gmail/${encodeURIComponent(id)}/inbox`, { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 404: MAIL_NOT_CONNECTED });
}

/** DELETE /api/mail/gmail/{id} removes that Gmail token. Resolves only on a 204. */
export async function disconnectGmail(id: string): Promise<void> {
  const response = await request(`/api/mail/gmail/${encodeURIComponent(id)}`, { method: 'DELETE' });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}

/** GET /api/mail/microsoft: 403 when no Microsoft account is connected, 503 when the server lacks the app. */
export function getMicrosoftMailBox(): Promise<MailBox> {
  return readMailBox('/api/mail/microsoft', { headers: JSON_HEADERS },
    { 403: MAIL_NOT_CONNECTED, 503: MICROSOFT_MAIL_NOT_CONFIGURED });
}

/** POST /api/mail/imap: the password travels only in this request body and is never repeated or logged. */
export function postImapMailBox({ host, username, password }: ImapMailRequest): Promise<MailBox> {
  return readMailBox('/api/mail/imap', {
    method: 'POST',
    headers: JSON_BODY_HEADERS,
    body: JSON.stringify({ host, username, password }),
  }, { 400: MAIL_REQUEST_INVALID, 403: MAIL_LOGIN_FAILED, 429: MAIL_TOO_MANY_REQUESTS });
}

/** DELETE /api/mail/microsoft removes this account's Microsoft token. Resolves only on a 204. */
export async function disconnectMicrosoftMail(): Promise<void> {
  const response = await request('/api/mail/microsoft', { method: 'DELETE' });
  if (response.status !== 204) throw new Error(BAD_SHAPE);
}
