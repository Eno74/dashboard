// Data model of the contests listing. Spec: docs/data-model.md. Timestamps are RFC 3339 strings unless noted.

/**
 * Dev-Event (Korean curated list, `대회` items), Devpost (online), Devfolio, Unstop,
 * MLH (online events), Contest Korea (IT contests), Linkareer (student contests),
 * ThinkGood (씽굿), All-Con (올콘) and Wevity (위비티).
 */
export type HackathonSource =
  | 'devevent'
  | 'devpost'
  | 'devfolio'
  | 'unstop'
  | 'mlh'
  | 'contestkorea'
  | 'linkareer'
  | 'thinkgood'
  | 'allcon'
  | 'wevity';

/** What `start`..`end` spans: registration, the event itself, or the submission window. */
export type HackathonPeriodKind = 'apply' | 'event' | 'submission';

/**
 * Contest field. 'hackathon': hackathons and other development contests; 'it': IT·SW·game
 * contests that are not hackathons; 'science': science·engineering·data·AI; 'idea': planning·
 * idea·startup·marketing; 'design': design·video·photo·art·character; 'etc': everything else;
 * 'event': a notice that is not a contest (promotion, race, call for members), never with
 * another field.
 */
export type ContestField = 'hackathon' | 'it' | 'science' | 'idea' | 'design' | 'etc' | 'event';

/** Who may enter: 'teen' (초·중·고·청소년), 'university' (대학·대학원생), 'adult' (일반인·직장인). */
export type ContestTarget = 'teen' | 'university' | 'adult';

/** The same contest as listed by another source, merged into one item. */
export interface HackathonAlias {
  id: string;
  source: HackathonSource;
  /** https URL of that source's page. */
  url: string;
}

/** One open or upcoming contest (hackathons included) gathered by the server; read-only. */
export interface Hackathon {
  /** `<source>:<upstream id or url>`; unique within a list. */
  id: string;
  source: HackathonSource;
  title: string;
  /** https URL of the event page. */
  url: string;
  /** Organizer; '' when the source gives none. */
  host: string;
  online: boolean;
  /** Offline venues. Empty for online-only events and offline ones without a known place. */
  places: HackathonPlace[];
  /** null when the source does not say (Devpost). */
  free: boolean | null;
  /** Topic tags (Dev-Event) or themes (Devpost). */
  tags: string[];
  /** Prize as plain text, e.g. '$100,000'; '' when none is given. */
  prize: string;
  periodKind: HackathonPeriodKind;
  /** One or more fields, never empty; hackathon-only sources give ['hackathon']. */
  fields: ContestField[];
  /** `YYYY-MM-DD` when the source gives no time, otherwise RFC 3339 with +09:00. */
  start: string | null;
  /** Same format as `start`; a date-only end lasts until 24:00 Asia/Seoul of that day. */
  end: string;
  /** In the order teen, university, adult, no repeats; [] when the source does not say, all three for 누구나. */
  targets: ContestTarget[];
  /** Other sources listing the same contest, merged into this item; [] when none. */
  others: HackathonAlias[];
  /** Unix ms the server first saw the contest; 0 when it was already listed when tracking began. */
  addedAt: number;
  /** `end` before it changed within the last 14 days; null when it did not. */
  previousEnd: string | null;
}

export type ContestMarkStatus = 'interested' | 'applied' | 'hidden';

/** GET/PUT /api/contest-marks: a mark an account puts on a contest, saved on the server. */
export interface ContestMark {
  /** `Hackathon.id` (or the id of one of its `others`). */
  id: string;
  status: ContestMarkStatus;
  /** Unix ms. */
  updatedAt: number;
  /** The contest as it was when marked, so the mark still shows after the contest leaves the list; '' when not saved. */
  title: string;
  /** https link, '' when not saved. */
  url: string;
  /** `Hackathon.end` when marked, null when not saved. */
  end: string | null;
}

/** The latest judge score of a harness contest; any part the judge did not write is null. */
export interface HarnessScore {
  stage: string | null;
  total: number | null;
  target: number | null;
  verdict: string | null;
}

/**
 * One contest of the contest harness export. Every text is an agent's, written after reading pages strangers wrote: it is
 * shown as text only, and `url` is linked only when it is http(s).
 */
export interface ContestControl {
  action: string;
  label: string;
  concept?: number;
  expected_request?: string;
}

export interface HarnessEntry {
  controls?: ContestControl[];
  /** `[a-z0-9-]+`. */
  id: string;
  title: string;
  organizer: string;
  /** '' or an http(s) link. */
  url: string;
  /** The harness's own date text: 'YYYY-MM-DD', optionally with a time and offset. */
  deadline: string | null;
  /** The harness state: gate_pass, hold, routed, running, plan_review, awaiting_approval, … */
  state: string;
  type: string | null;
  level: number | null;
  priority: number | null;
  /** Open questions of a contest on hold. */
  questions: string[];
  reasons: string[];
  latestScore: HarnessScore | null;
  updatedAt: string | null;
  /** Unix ms the dashboard first saw the contest in `state`. */
  since: number | null;
  /** gate_pass only: the deadline is closer than the contest's level needs (마감 빠듯); auto-start skips it. */
  tight?: boolean;
  /** gate_pass only, sent to the owner: the owner chose to run it (진행); otherwise it is on hold (보류). */
  approved?: boolean;
  /** Sent to the owner only, for routed, running, plan_review, awaiting_approval and hold: the session's latest reply. */
  lastReply?: HarnessReply;
  /** awaiting_approval only: the harness recorded the owner's submit approval for the current request. */
  submitApproved?: boolean;
  /** Sent to the owner only, awaiting_approval only: the final, signed PDFs the owner approves and then sends himself. */
  finalFiles?: HarnessFinalFile[];
}

/**
 * One final PDF of a contest waiting for the submit approval. `name` is an agent's text (shown as text only); the file is
 * fetched from the harness on each download (`GET /api/contest-harness/finals/{id}/{sha256}`) when `size` is at most 15 MiB.
 */
export interface HarnessFinalFile {
  name: string;
  /** 64 lowercase hex digits; names the file. */
  sha256: string;
  /** Bytes, null when the file no longer matches the record. */
  size: number | null;
  pages: number | null;
}

/**
 * The final message of a contest session's latest finished run, as its agent wrote it (at most 3500 characters, may span
 * lines). Untrusted like every export text: shown as plain text only.
 */
export interface HarnessReply {
  /** Changes when a new run finishes. */
  runId: string;
  /** RFC 3339, when the session wrote it. */
  at: string;
  text: string;
  /** request_id of the owner's latest reply the harness recorded. */
  answeredRequestId?: string;
}

/** The contest auto-start switch, sent to the owner only. */
export interface HarnessAutoStart {
  enabled: boolean;
  /** The command result code that turned it off, with when; null when the owner set it. */
  stoppedCode: string | null;
  stoppedAt: number | null;
  /** The latest launch it sent that the harness accepted. */
  launchedId: string | null;
  launchedAt: number | null;
}

/** Something on a contest that needs the owner: a code and the next step. */
export interface HarnessAttention {
  id: string;
  code: string;
  next: string | null;
}

export interface HarnessSnapshot {
  /** RFC 3339, when the harness wrote the export. */
  generatedAt: string;
  /** Contests per state, all of them (entries may list fewer). */
  counts: Record<string, number>;
  entries: HarnessEntry[];
  attention: HarnessAttention[];
}

/** GET /api/contest-harness: the latest valid export the server pulled and how the latest pull went. */
export interface HarnessStatus {
  newWorkFrozen?: boolean | null;
  canCommand?: boolean;
  autoStart?: HarnessAutoStart;
  /** The server has the DASHBOARD_CONTEST_EXPORT_* settings. */
  enabled: boolean;
  /** Unix ms of the pull that gave `snapshot`. */
  pulledAt: number | null;
  /** Unix ms of the latest pull. */
  attemptedAt: number | null;
  /** Failure code of the latest pull, null when it succeeded. */
  error: string | null;
  /** Unix ms of the first of the failures in a row. */
  failingSince: number | null;
  /** Null until the first valid export. */
  snapshot: HarnessSnapshot | null;
}

/** One offline venue. */
export interface HackathonPlace {
  /** ISO 3166-1 alpha-2 code, e.g. 'KR', 'US'; '' when the country could not be identified. */
  country: string;
  /**
   * KR: one of the 17 short 시/도 names (서울 부산 대구 인천 광주 대전 울산 세종 경기 강원 충북 충남 전북 전남 경북 경남 제주).
   * Elsewhere the state/province in English, US and CA abbreviations expanded ('California', 'Ontario'). '' when unknown.
   */
  region: string;
  /** Place as the source gives it, for display: '서울 강남구', 'London, Ontario'. */
  label: string;
}

/** GET /api/hackathons: items ending soonest first; `failed` lists sources whose latest fetch failed. */
export interface HackathonList {
  items: Hackathon[];
  failed: HackathonSource[];
}

/**
 * An item passes when one of its sources (its own or a merged one in `others`) is not
 * hidden, at least one of its fields is shown (`event` only while `showEvents` is on, any
 * other field unless hidden), it has no targets or one of them is not hidden, it is free or
 * `freeOnly` is off, and it is online while `online` is on, offline with no place of a known
 * country, or has a place matching one of `places`. Sources, fields and targets are stored
 * as hidden so newly added ones show up; events are the exception and start hidden.
 */
export interface HackathonFilter {
  hiddenSources: HackathonSource[];
  /** Never holds `event`; `showEvents` decides it. */
  hiddenFields: ContestField[];
  hiddenTargets: ContestTarget[];
  online: boolean;
  /**
   * Picked places: a country code (`'KR'`, every region of it, including places whose
   * region is unknown) or `<country>:<region>` (`'KR:서울'`, `'US:California'`).
   */
  places: string[];
  freeOnly: boolean;
  /** Show notices that are not contests (`event` field); off unless picked. */
  showEvents: boolean;
}
