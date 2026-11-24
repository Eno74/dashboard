// Data model of the mail screen. Spec: docs/data-model.md. Timestamps are RFC 3339 strings unless noted.

/** Gmail and Microsoft connect through their own OAuth on the server; naver and imap use an app password kept in this browser. */
export type MailProvider = 'gmail' | 'microsoft' | 'naver' | 'imap';

/**
 * One mailbox listed on this device (`dashboard:mailAccounts:<accountId>`). Never holds a password:
 * IMAP app passwords live encrypted in IndexedDB `dashboard-mail` under the same id.
 */
export interface MailAccount {
  /** Browser-made UUID; also the key of its cache and password. */
  id: string;
  provider: MailProvider;
  /** Display name chosen by the user, 1-40 characters. */
  label: string;
  /** IMAP host (`imap.naver.com` for naver); '' for gmail and microsoft. */
  host: string;
  /** IMAP login name; for gmail the connected `GmailAccount.id`; '' for microsoft. */
  username: string;
}

/** GET /api/mail/gmail: a Gmail mailbox connected to this dashboard account, independent of the login Google account. */
export interface GmailAccount {
  /** Google account id (`sub`), digits only. */
  id: string;
  /** Gmail address, shown as the default label. */
  email: string;
}

/** One inbox message summary with a one-line plain-text preview of the body; the full body comes as `MailBody` when opened. */
export interface MailMessage {
  /** Provider message id (IMAP: UID), unique within its mailbox. */
  id: string;
  /** Sender display name, or the address when there is no name. */
  from: string;
  /** Sender address; '' when unknown. */
  fromAddress: string;
  /** '' when the message has no subject. */
  subject: string;
  /** Start of the body as plain text on one line (whitespace collapsed, HTML stripped), at most 200 characters; '' when none. */
  preview: string;
  /** RFC 3339 receive time; null when the provider gave none that parses. */
  date: string | null;
  unread: boolean;
  /** https link that opens the message in the provider's webmail; '' when there is none (IMAP). */
  url: string;
}

/** GET /api/mail/gmail, GET /api/mail/microsoft, POST /api/mail/imap: newest first, at most 20. */
export interface MailBox {
  /** Unread messages in the inbox; null when the provider did not report it. */
  unread: number | null;
  messages: MailMessage[];
}

/**
 * GET /api/mail/gmail/{id}/messages/{messageId}, GET /api/mail/microsoft/messages/{messageId},
 * POST /api/mail/imap/messages/{uid}: the full body of one opened message, attachments excluded.
 * Kept only in memory while the mail page is open, never in browser storage.
 */
export interface MailBody {
  /** 'html' is untrusted markup, shown only sanitized in a sandboxed frame. */
  contentType: 'text' | 'html';
  /** The body decoded to text, at most 4 MiB of UTF-8; '' when the message has no text part. */
  content: string;
  /** Inline images the HTML references as `cid:<contentId>`; [] for text. */
  images: MailImage[];
}

/** One inline (cid:) image of an HTML body: a raster type, never SVG. */
export interface MailImage {
  /** Content-ID without angle brackets. */
  contentId: string;
  contentType: 'image/png' | 'image/jpeg' | 'image/gif' | 'image/webp' | 'image/avif' | 'image/bmp';
  /** Standard base64 of the image bytes. */
  data: string;
}

/** POST /api/mail/imap and POST /api/mail/imap/messages/{uid} body. Port is always 993 (implicit TLS). */
export interface ImapMailRequest {
  host: string;
  username: string;
  password: string;
}
