// Made-up example data for `npm run demo`. Nothing here is a real person, schedule, mail or price.
// Dates are relative to the moment the demo starts, so the screens always look current.
import type { Hackathon, HarnessStatus } from '../src/hackathons/model.ts';
import type {
  Account, CalendarEvent, CryptoTicker, Dorm, DormMenu, EconomyIndicator, Link, LinkStatus, MemoSection,
  TimetableEntry, TimetableSettings, Todo,
} from '../src/lib/model.ts';
import type { GmailAccount, MailBody, MailBox } from '../src/mail/model.ts';
import type { ServerProcess, ServerSample, ServerStatus, VmStatus } from '../src/serverstatus/model.ts';
import type { StocksLink, StocksSummary } from '../src/stockslink/model.ts';

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const GIB = 1024 ** 3;
const started = Date.now();

function day(offset: number): Date {
  const date = new Date(started);
  date.setHours(0, 0, 0, 0);
  date.setDate(date.getDate() + offset);
  return date;
}

/** Local 'YYYY-MM-DD', `offset` days from today. */
function dateOf(offset: number): string {
  const date = day(offset);
  return [date.getFullYear(), date.getMonth() + 1, date.getDate()].map((n) => String(n).padStart(2, '0')).join('-');
}

function at(offset: number, hour: number, minute = 0): string {
  const date = day(offset);
  date.setHours(hour, minute);
  return date.toISOString();
}

const ago = (ms: number) => new Date(started - ms).toISOString();

export const account: Account = { id: 1, email: 'demo@example.com' };

export const links: Link[] = [
  ['GitHub', 'https://github.com/'],
  ['MDN', 'https://developer.mozilla.org/'],
  ['Go 문서', 'https://go.dev/'],
  ['React', 'https://react.dev/'],
  ['SQLite', 'https://sqlite.org/'],
  ['위키백과', 'https://ko.wikipedia.org/'],
].map(([title = '', url = '']) => ({ title, url, home: true, icon: '', monitor: true }));

export const linkStatus: LinkStatus[] = links.map(({ url }, i) => ({
  url, up: i !== 4, code: i === 4 ? 0 : 200, error: i === 4 ? 'timeout' : '', ms: 80 + i * 35, checkedAt: started - MINUTE,
}));

export const memos: MemoSection[] = [
  ['장보기', '우유\n식빵\n바나나'],
  ['읽을 책', '운영체제 입문 3장\n분산 시스템 이야기'],
  ['아이디어', '메모를 태그로 묶어 보기'],
].map(([name = '', body = ''], i) => ({ id: i + 1, name, body, position: i, updatedAt: ago(i * HOUR) }));

export const todos: Todo[] = [
  { id: 1, title: '알고리즘 과제 3번 풀기', done: false },
  { id: 2, title: '도서관 책 반납', done: false },
  { id: 3, title: '발표 자료 초안 만들기', done: false },
  { id: 4, title: '자전거 바퀴 바람 넣기', done: true },
];

export const calendar: CalendarEvent[] = [
  { id: 'e1', title: '겨울 스터디 주간', start: dateOf(-1), end: dateOf(3), allDay: true },
  { id: 'e2', title: '팀 회의', start: at(0, 14), end: at(0, 15), allDay: false, location: '2층 회의실' },
  { id: 'e3', title: '저녁 러닝', start: at(0, 19, 30), end: at(0, 20, 30), allDay: false },
  { id: 'e4', title: '치과', start: at(1, 10), end: at(1, 11), allDay: false },
  { id: 'e5', title: '프로젝트 발표', start: at(2, 13), end: at(2, 14, 30), allDay: false, location: '온라인' },
  { id: 'e6', title: '영화 모임', start: at(4, 18), end: at(4, 21), allDay: false },
  { id: 'e7', title: '바다 여행', start: dateOf(6), end: dateOf(9), allDay: true },
  { id: 'e8', title: '독서 모임', start: at(-3, 19), end: at(-3, 21), allDay: false },
  { id: 'e9', title: '사진 수업', start: at(10, 11), end: at(10, 12), allDay: false },
];

export const semester = '2026-2';
export const timetableSettings: TimetableSettings = { semester, eclassCourses: {} };
export const timetable: TimetableEntry[] = ([
  ['자료구조', 1, '10:00', '11:50', '가람관 201'],
  ['선형대수', 2, '09:00', '10:50', '나래관 105'],
  ['웹 프로그래밍', 2, '13:00', '14:50', '가람관 302'],
  ['자료구조', 3, '10:00', '10:50', '가람관 201'],
  ['글쓰기', 4, '11:00', '12:50', '다온관 110'],
  ['운영체제', 5, '13:00', '15:50', '가람관 401'],
] as const).map(([course, weekday, start, end, room]) => ({
  course, day: weekday, start, end, room, professor: '홍길동', subjectCode: '', section: '',
}));

const MENUS: readonly (readonly [string[], string[], string[]])[] = [
  [['토스트', '달걀프라이', '우유'], ['카레라이스', '콩나물국', '깍두기'], ['비빔밥', '된장국', '과일']],
  [['시리얼', '요거트'], ['제육볶음', '미역국', '상추쌈'], ['잔치국수', '김치전']],
  [['주먹밥', '유부국'], ['돈가스', '양배추샐러드', '수프'], ['순두부찌개', '계란말이']],
];

export function meals(dorm: Dorm): DormMenu {
  const monday = -((day(0).getDay() + 6) % 7);
  return {
    dorm,
    week: '예시 식단',
    days: Array.from({ length: 7 }, (_, i) => {
      const [breakfast, lunch, dinner] = MENUS[i % MENUS.length] as (typeof MENUS)[number];
      return { date: dateOf(monday + i), breakfast, lunch, dinner };
    }),
  };
}

export const stocksLink: StocksLink = { url: 'https://stocks.example.com' };
export const stocksSummary: StocksSummary = {
  asOf: ago(5 * MINUTE),
  weather: 'partly',
  items: [
    { symbol: 'DEMO1', name: '예시전자', currency: 'KRW', price: 10_000, changeRate: 1, grade: 1 },
    { symbol: 'DEMO2', name: '샘플화학', currency: 'KRW', price: 20_000, changeRate: -0.5, grade: 0 },
    { symbol: 'DEMO3', name: 'Example Inc.', currency: 'USD', price: 100, changeRate: 2, grade: 2 },
  ],
};

export function crypto(markets: readonly string[]): CryptoTicker[] {
  return markets.map((market, i) => {
    const previousClose = 1000 * (i + 1);
    const changeRate = i % 2 === 0 ? 1 : -1;
    const change = (previousClose * changeRate) / 100;
    return { market, price: previousClose + change, previousClose, change, changeRate, tradeValue24h: 1_000_000, at: ago(0) };
  });
}

export const economy: EconomyIndicator[] = [
  { category: '예시', name: '한국은행 기준금리', value: 1, unit: '%', period: '202601' },
  { category: '예시', name: '원/달러 환율', value: 1000, unit: '원', period: '20260101' },
  { category: '예시', name: '소비자물가지수', value: 100, unit: '', period: '202601' },
  { category: '예시', name: '국고채수익률(3년)', value: 2, unit: '%', period: '20260101' },
];

const contest = (id: number, title: string, end: number, more: Partial<Hackathon> = {}): Hackathon => ({
  id: `devevent:demo-${id}`, source: 'devevent', title, url: `https://example.com/contests/${id}`, host: '예시 재단',
  online: true, places: [], free: true, tags: ['예시'], prize: '100만 원', periodKind: 'apply', fields: ['hackathon'],
  start: dateOf(-10), end: dateOf(end), targets: ['university', 'adult'], others: [], addedAt: started - 48 * HOUR,
  previousEnd: null, ...more,
});

export const contests: Hackathon[] = [
  contest(1, '작은 웹 서비스 해커톤', 2),
  contest(2, '공공데이터 아이디어 공모전', 5, { fields: ['idea'], prize: '300만 원' }),
  contest(3, '접근성 앱 개발 대회', 9, { fields: ['it'], online: false, places: [{ country: 'KR', region: '서울', label: '서울 마포구' }] }),
  contest(4, '동네 지도 디자인전', 14, { fields: ['design'], targets: ['teen', 'university', 'adult'] }),
  contest(5, '오픈소스 기여 챌린지', 21, { prize: '' }),
  contest(6, '환경 센서 데이터 분석 대회', 30, { fields: ['science'], prize: '500만 원' }),
];

export const harness: HarnessStatus = {
  enabled: false, pulledAt: null, attemptedAt: null, error: null, failingSince: null, snapshot: null,
};

export const gmailAccounts: GmailAccount[] = [{ id: '1', email: 'demo@example.com' }];

const MAILS: readonly (readonly [string, string, string, number, boolean])[] = [
  ['동네 도서관', '예약하신 책이 도착했습니다', '3일 안에 1층 안내 데스크에서 찾아가세요.', 0.3, true],
  ['스터디 모임', '이번 주 발표 순서 안내', '목요일 발표는 두 팀입니다. 자료는 전날까지 올려 주세요.', 2, true],
  ['예시 클라우드', '월간 사용량 보고서', '지난달 사용량은 무료 한도 안에 있습니다.', 6, false],
  ['자전거 가게', '정비가 끝났습니다', '영업시간 안에 언제든 찾아가실 수 있습니다.', 26, false],
  ['주간 개발 소식', '이번 주 읽을거리 다섯 편', '브라우저 애니메이션을 부드럽게 만드는 방법 외 네 편', 50, false],
];

export const inbox: MailBox = {
  unread: 2,
  messages: MAILS.map(([from, subject, preview, hours, unread], i) => ({
    id: `m${i + 1}`, from, fromAddress: `sender${i + 1}@example.com`, subject, preview, date: ago(hours * HOUR), unread, url: '',
  })),
};

export function mailBody(id: string): MailBody | null {
  const message = inbox.messages.find((candidate) => candidate.id === id);
  return message === undefined ? null
    : { contentType: 'text', content: `안녕하세요.\n\n${message.preview}\n\n이 메일은 예시 데이터입니다.`, images: [] };
}

const limits = { warn: 80, problem: 95 };
const thresholds = { cpu: limits, memory: limits, disk: limits, temperature: limits };

export function serverStatus(): ServerStatus {
  return {
    at: Date.now(), level: 'ok', reasons: [], thresholds, uptimeSeconds: 12 * 86_400,
    cpu: { percent: 18, cores: [22, 14, 19, 17], load: [0.6, 0.5, 0.4] },
    memory: { total: 16 * GIB, used: 6 * GIB, percent: 37.5, swapTotal: 0, swapUsed: 0 },
    gpu: null,
    disks: [{ mount: '/', total: 500 * GIB, used: 210 * GIB, percent: 42 }],
    network: [{ name: 'eth0', rxRate: 120_000, txRate: 45_000, rxTotal: 80 * GIB, txTotal: 25 * GIB }],
    temperatures: [{ name: 'CPU', celsius: 47 }],
    units: ['web', 'database', 'backup'].map((name) => ({
      name, up: true, state: 'active (running)', lastRunFailed: false, changedAt: started - 72 * HOUR,
    })),
    reporters: [], unavailable: [],
    backup: { result: 'success', startedAt: null, succeededAt: started - 9 * HOUR, failedAt: null, nextAt: started + 15 * HOUR },
  };
}

/** A day of samples, one every 5 minutes, as smooth waves. */
export function serverHistory(): ServerSample[] {
  return Array.from({ length: 288 }, (_, i) => ({
    at: Date.now() - (287 - i) * 5 * MINUTE,
    cpu: 20 + 12 * Math.sin(i / 14) + 5 * Math.sin(i / 3), memory: 38 + 4 * Math.sin(i / 40), disk: 42, gpu: null, gpuMemory: null,
  }));
}

export const processes: ServerProcess[] = [
  { user: 'demo', command: 'database', memoryBytes: 1.2 * GIB },
  { user: 'demo', command: 'web', memoryBytes: 0.3 * GIB },
];

export const vm: VmStatus = {
  enabled: false, level: 'ok', reasons: [], thresholds, online: false, receivedAt: null, attemptedAt: null, error: null,
  uptimeSeconds: null, cpu: null, memory: null, disk: null, container: null,
};
