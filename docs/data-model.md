# 데이터 모델

이슈 #1의 데이터 모델 문서다. [모듈 경계](architecture.md)와 함께 읽는다. Todo, 링크, 메모와 시간표는 SQLite에 저장하고, 대시보드 배치는 기기별 브라우저 저장소에 둔다. 외부 응답은 아래 목표 계약과 미확인 가정을 따른다.

## 1. 현재 상태와 규칙 충돌

| 항목 | 확인한 상태 |
|---|---|
| 기존 Todo | [`todo.go`](../cmd/server/todo.go)의 `id: int64`, `title: string`, `done: bool`. SQLite에 영속 저장한다. |
| SQLite | [`schema.sql`](../cmd/server/schema.sql)을 서버가 embed해 시작할 때 적용한다. 링크도 SQLite에 저장한다. |
| 웹 | `web/` 홈페이지가 브라우저 로컬 저장소를 사용한다. 학교 연동은 검증되지 않았다. |
| 범위 | Todo는 기존 API를 유지한다. Vaultwarden은 바로가기만 제공하며 비밀번호·복구키 엔티티를 만들지 않는다. CPU·GPU·메모리 사용량과 AI 사용량도 모델에 넣지 않는다. |

Google Calendar 연동은 배포 후 추가한다. OAuth 자격 증명은 서버 환경변수로만 읽으며 SQLite에 저장하지 않는다.

## 2. 공통 계약

- JSON 필드명은 camelCase다. 기존 Todo의 필드와 API 모양은 바꾸지 않는다.
- 서버가 발급하는 Todo·메모 ID는 SQLite `INTEGER PRIMARY KEY AUTOINCREMENT`를 사용한다. 삭제한 ID를 재사용하지 않아 다른 PC의 오래된 캐시가 새 항목을 수정하지 않게 한다.
- 링크 목록과 시간표는 묶음 교체이므로 개별 항목의 영구 공개 ID를 만들지 않는다. 위젯 인스턴스 ID는 브라우저에서 만든 UUID 문자열이다.
- API의 시각은 시간대 오프셋을 포함한 RFC 3339 문자열, SQLite의 시각은 Unix 밀리초 `INTEGER`, 캐시 시각은 `Date.now()` 밀리초다.
- 날짜는 `YYYY-MM-DD`, 요일은 ISO 번호 `1`(월)~`7`(일), 시간표 시각은 `HH:MM`이며 학교 시간대 `Asia/Seoul`로 해석한다.
- 두 PC의 동시 저장은 **서버가 마지막으로 성공시킨 저장이 이긴다**. 기기 시계로 승자를 고르거나 병합하지 않는다. 메모는 섹션별, 링크·학기 시간표는 묶음별로 저장한다. 배치는 기기마다 따로라 충돌하지 않는다.
- 서버를 원본으로 하는 데이터의 브라우저 캐시는 읽기용 사본이다. 서버 저장에 실패한 입력을 저장 완료로 표시하거나 다음 접속 때 자동 전송하지 않는다.

## 3. 서버 SQLite에 둘 데이터

| 엔티티 / 테이블 | 필드와 형식 | 식별·관계·저장 규칙 |
|---|---|---|
| `Todo` / `todos` | `id: number`, `title: string`, `done: boolean` | PK `id`. 현재 메모리 데이터를 대체할 영속 저장소. eclass 할 일과 별개의 수동 할 일이다. |
| `Link` / `links` | `title: string`, `url: string` | 내부 PK `position: integer`가 배열 순서다. 시작화면·대시보드가 같은 목록을 사용한다. 목록 전체를 트랜잭션으로 교체한다. |
| `MemoSection` / `memo_sections` | `id: number`, `name: string`, `body: string`, `position: number`, `updatedAt: string` | PK `id`. 섹션 하나에 이름·평문 본문 하나. `position`은 0부터 시작하며 목록은 이 순서다. `updated_at`은 서버가 기록한다. |
| `TimetableEntry` / `timetable_entries` | `course: string`, `day: 1..7`, `start: string`, `end: string`, `room: string`, `professor: string` | 내부 PK `id`, 묶음 키 `semester: string`. `(semester)` 인덱스. 한 행은 수업 하나의 요일별 시간 구간이며 같은 수업이 여러 행일 수 있다. |

- 링크는 비밀값을 포함하지 않는 `http`/`https` 바로가기다. Vaultwarden 로그인 정보, 토큰 포함 URL, 검색어 기록을 저장하지 않는다.
- 메모 생성 시 빈 본문으로 맨 뒤에 추가한다. 이동·삭제 시 순서를 다시 매긴다. 섹션 수정과 순서 변경은 한 트랜잭션으로 처리한다.
- 배치 문서(`DashboardLayout`)는 브라우저 저장소에만 둔다(4절 `dashboard:layout`). 기기마다 위젯 구성·위치·위젯 설정(`config`: 시간표 학기, eclass 과목 연결, 식단 학사 등)이 따로이며 서버에 올리지 않는다. 형식이 맞지 않는 저장값은 버리고 기본 배치를 쓴다.
- 학기 묶음은 API·웹 클라이언트에서 `Timetable { semester, entries }`로 다룬다. 서버의 학기별 GET/PUT 본문은 `TimetableEntry[]`이며 학기는 경로에 있다.
- **가정:** 학기는 `{연도}-{1|2|summer|winter}`(예: `2026-2`)로 정규화한다. FOR-S 원래 코드·교시·분반·복수 요일의 변환 가능성은 확인하지 않았다. 실패한 수집을 빈 시간표로 저장하지 않는다.
- 사용자 1명이므로 사용자·계정 테이블, 소유자 FK, 별도 과목 마스터 테이블을 만들지 않는다. 시간표의 `course` 이름과 eclass `Course.id`를 같은 과목이라고 자동 연결하지 않는다.
- 캘린더 이벤트·eclass 원문·학교 로그인 정보·OAuth 토큰은 SQLite에 저장하지 않는다.

### 위젯 배치의 하위 엔티티

| 엔티티 | 필드 | 제약 |
|---|---|---|
| `WidgetInstance` | `id: string`, `type: string`, `config: Record<string, unknown>` | `id`는 문서 내 유일한 UUID, `type`은 등록 키. `config`에는 표시 옵션·리소스 참조만 두며 비밀값은 넣지 않는다. |
| `GridItem` | `i: string`, `x: number`, `y: number`, `w: number`, `h: number` | `i = WidgetInstance.id`. 좌표는 0 이상 정수, 크기는 양의 정수. 화면 너비 구간별 같은 `i`는 한 번만 등장한다. |

`layouts`의 키는 `lg`, `md`, `sm` 같은 화면 너비 구간이다. 구간별 격자 열 수·최소 크기는 웹 위젯 레지스트리가 정한다. 알 수 없는 위젯 종류는 문서에서 삭제하지 않고 해당 자리만 비활성 표시한다.

## 4. 브라우저의 로컬 설정과 캐시

브라우저 로컬 저장소는 각 프로필별 저장소이며 비밀 저장소나 동기화 DB가 아니다.

| 키 | 값 | 원본·용도 |
|---|---|---|
| `dashboard:settings` | `Settings { weatherLocation: GeoLocation \| null }` | 기기별 날씨 좌표(권한을 받은 현재 위치 또는 수동 입력). 서버에 올리지 않는다. 예전 `calendarViews`가 있으면 해당 달력 위젯의 `config.view`(`'month'`/`'agenda'`)로 옮기고, 새 배치 저장이 성공한 뒤에만 지운다. |
| `dashboard:cache:links` | `Cached<Link[]>` | 서버 링크 목록. 오프라인 시작화면에서도 사용한다. |
| `dashboard:cache:memo` | `Cached<MemoSection[]>` | 서버 메모 목록. 오프라인에는 마지막 저장본을 읽는다. |
| `dashboard:cache:todos` | `Cached<Todo[]>` | 서버 할 일 목록(`GET /api/todos`, id 순). 할 일 위젯이 먼저 표시하고 기기 사이 공유는 서버가 기준이다. |
| `dashboard:layout` | `DashboardLayout` | 이 기기의 대시보드 배치와 위젯 설정. 서버에 올리지 않는다. 예전 서버 배치 캐시(`dashboard:cache:layout`)가 있으면 이전하며, 새 저장에 성공한 뒤에만 유효한 원본을 지운다. |
| `dashboard:cache:timetable:<semester>` | `Cached<Timetable>` | 학기별 서버 시간표. 다른 학기 위젯의 데이터·오류·갱신 시각과 분리한다. |
| `dashboard:cache:weather` | `Cached<Weather>` | Open-Meteo 직접 조회. 위치를 바꾸면 이전 위치 캐시는 초기화한다. |
| `dashboard:cache:weatherOrigin` | `GeoLocation \| null` | 날씨 캐시의 좌표와 설정이 일치하는지 확인한다. |
| `dashboard:cache:meals:<dorm>` | `Cached<DormMenu>` | `kb`·`sunglim`·`surim`별 이번 주 식단. 각 생활관의 데이터·오류·갱신 시각을 별도로 보존한다. |

`Todo`는 3절의 기존 서버 엔티티를 그대로 캐시하며 브라우저 전용 엔티티를 따로 두지 않는다. 할 일 위젯은 추가(`POST`), 완료 전환(`PATCH`), 삭제(`DELETE`)를 서버에 먼저 반영하고 성공한 뒤 `todos` 캐시를 다시 받는다.

기존 단일 시간표·식단 캐시는 그 값의 학기·생활관 키로 이전한다. 저장 실패 시 유효한 원본은 남겨 재시도할 수 있게 한다. 자동 갱신은 현재 배치에 설정된 대상과 화면에 마운트된 위젯의 대상을 합쳐 중복을 제거한다. 아직 배치를 저장하지 않은 기본 위젯과 최초 조회가 실패한 대상도 재시도한다.

### 캐시 상태 계약

`Cached<T> = { data: T | null, fetchedAt: number | null, error: CacheError | null }`, `CacheError = { message: string, at: number }`.

- 최초 상태는 세 필드 모두 `null`이다. 성공한 빈 배열은 `data: []`이며 미수집 상태와 다르다.
- 성공하면 데이터와 **마지막 성공 시각**을 교체하고 오류를 지운다. 실패하면 기존 데이터·성공 시각을 보존하고 오류·오류 시각만 갱신한다.
- 같은 키 갱신은 순서대로 실행하고, 서로 다른 키는 독립적으로 처리한다.
- 오류 메시지는 고정된 사용자용 설명으로 정규화한다. 응답 원문, 요청 헤더, 쿠키, OAuth 코드·토큰을 캐시에 기록하지 않는다. 현재 캐시 함수는 전달된 오류 메시지를 그대로 저장하므로 앞으로의 source가 정규화를 책임진다.
- 학교 연동은 미구현이다. 실제 응답 확인 후 실패 시 기존 스냅샷을 보존하도록 설계한다.
- 위치 변경·연동 해제 같은 명시적 초기화는 해당 키의 갱신과 직렬화한다. 이전 설정에서 시작한 요청이 초기화 뒤의 캐시를 덮어쓰지 않게 하며, 새 위치 조회가 실패하면 이전 위치를 대신 표시하지 않는다.

### 브라우저 전용 엔티티

| 엔티티 | 필드와 형식 | 식별·의미 |
|---|---|---|
| `GeoLocation` | `name: string`, `latitude: number`, `longitude: number` | 사용자가 설정한 표시명과 좌표. 자동 위치 권한을 기본 요구하지 않는다. |
| `Weather` | `location: string`, `current: CurrentWeather`, `daily: DailyForecast[]` | 설정 위치의 날씨 스냅샷. `location`은 표시용 이름이다. |
| `CurrentWeather` | `time: string`, `temperature: number`, `weatherCode: number`, `windSpeed: number` | 관측·예보 시각은 RFC 3339, 단위는 °C·km/h, 날씨는 WMO 코드다. |
| `DailyForecast` | `date: string`, `weatherCode: number`, `min: number`, `max: number`, `precipitationProbability: number` | 날짜별 예보. 온도 °C, 강수확률 %. |
| `CalendarEvent` | `id: string`, `title: string`, `start: string`, `end: string`, `allDay: boolean`, `location?: string` | 일정 한 건(반복 일정은 인스턴스별). 종일이면 `start`·`end`는 `YYYY-MM-DD`(`end`는 포함하지 않는 날), 아니면 RFC 3339. 서버가 Google API에서 조회해 `GET /api/calendar/events`로 주며 SQLite에 저장하지 않는다. 브라우저 캐시 키는 `calendar`. |
| `DormMenu` | `dorm: 'kb' \| 'sunglim' \| 'surim'`, `week: string`, `days: DormMenuDay[]` | 생활관(KB·성림·수림학사) 한 곳의 한 주 식단. `week`는 사이트 표기(예: `2026년 11월 2주`). 서버가 `GET /api/meals`로 조회해 주며 SQLite에 저장하지 않는다. 브라우저 캐시 키는 `meals`. |
| `DormMenuDay` | `date: string`, `breakfast: string[]`, `lunch: string[]`, `dinner: string[]` | `date`는 `YYYY-MM-DD`, 월요일부터 일요일 순. 메뉴는 사이트의 쉼표 구분 항목이며 비어 있으면 `[]`. |

시계·검색·블랙홀 모션에는 영속 엔티티가 필요 없다.

## 5. eclass 모델 — 로그인 후 응답 미확인 가정

아래 필드는 **화면용 후보 계약**이지, 확인된 ILOS API 필드나 현재 구현된 타입이 아니다. 실제 URL·선택자·페이징·식별자 범위·완료/읽음 의미를 확인하지 않았다.

| 엔티티 | 후보 필드 | 후보 식별자·관계 |
|---|---|---|
| `EclassSnapshot` | `courses: Course[]`, `notices: Notice[]`, `tasks: EclassTask[]`, `messages: EclassMessage[]` | 현재 로그인 세션에서 수집한 상태 한 묶음. |
| `Course` | `id: string`, `name: string`, `professor: string` | `id`에 ILOS 과목 키를 정규화한다는 가정. |
| `Notice` | `id: string`, `courseId: string \| null`, `title: string`, `postedAt: string`, `url: string` | 과목 공지는 `courseId → Course.id`, 전체 공지는 null이라는 가정. 원본 ID가 과목 안에서만 유일하면 과목 키와 결합한다. |
| `EclassTask` | `id: string`, `courseId: string`, `kind: assignment \| quiz \| lecture \| other`, `title: string`, `dueAt: string \| null`, `done: boolean`, `url: string` | 과목·항목 종류를 포함해 ID 충돌을 피한다. `done`은 수집한 상태이며 대시보드에서 변경하지 않는다. |
| `EclassMessage` | `id: string`, `sender: string`, `title: string`, `sentAt: string`, `read: boolean`, `url: string` | 원본 메시지 키가 있다는 가정. 본문은 저장하지 않고 원문 바로가기를 제공한다. |

- 완료·읽음 상태나 날짜가 제공되지 않을 때 `false`, 현재 시각 같은 값을 만들어 넣지 않는다. 그 경우 nullable 등으로 후보 계약을 수정하고 문서·타입을 함께 맞춘 뒤 구현한다.
- 조회만으로 읽음 처리되는 메시지 상세 요청, 제출·발송·출석 등의 상태 변경 요청은 수집 경로에서 제외한다. 메시지 요약 조회의 부작용도 구현 전에 확인해야 한다.
- 실제 샘플 없이 과목·시간표 간 FK, 학교 내부 API 경로, 로그인·세션 재발급 방식을 확정하지 않는다.

## 6. 비밀값과 OAuth 수명

| 값 | 허용 위치·읽기 방법 | 금지 위치 |
|---|---|---|
| 기존 `DEPLOY_API_KEY` | 서버 프로세스가 환경변수로 읽음 | 코드·문서의 실제 값, 커밋, 로그, 브라우저, DB |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REFRESH_TOKEN` | 서버 환경변수로 주입(운영자가 ser8의 `server.env`에 설정) | 저장소의 실제 값, SQLite `oauth_tokens`, 브라우저, API 응답·로그 |
| `GOOGLE_CALENDAR_ICS_URL` | 서버 환경변수(`server.env`). 주소 자체가 비밀이므로 저장소·로그·응답에 넣지 않음 | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| Google access token | 서버 메모리에서만 사용 | 파일·DB·브라우저·로그 |
| eclass·FOR-S 세션 | Firefox가 관리하는 로그인 세션을 요청에 사용. 앱이 쿠키 값을 추출·직접 보관하지 않음 | 서버 전송, 프로젝트 파일, 앱 캐시·DB·로그 |
| 학교 비밀번호·복구키 | 프로젝트가 입력·보관하지 않음. Vaultwarden/Bitwarden을 사용 | 프로젝트의 모든 저장소 |

**설계 선택:** Google 최초 사용자 동의·refresh token 발급은 운영자가 별도 절차에서 수행하고 서버 환경에 주입한다. 프로젝트에는 OAuth 토큰을 저장하는 connect/callback API를 설계하지 않는다. 만료 access token 갱신은 메모리에서만 처리하고, refresh token이 폐기·교체되면 운영자가 환경변수를 갱신한다. 동의 화면 상태·만료 정책·필요한 읽기 전용 scope는 실제 Google 설정에서 확인해야 한다.

`DASHBOARD_DB`(DB 경로), `DASHBOARD_WEB_DIR`(정적 파일 경로), `DEPLOY_BASE_URL`(기존 상위 API 주소)은 비밀값이 아니다. 실제 비밀값이 든 `.env`나 발급 스크립트를 저장소에 만들지 않는다.

## 7. 남은 확인 사항

- FOR-S 시간표의 학기 코드·교시·세션 사용 가능성, eclass의 위 후보 필드·조회 부작용은 로그인 후 확인 전까지 미확인이다.
- 서버 인증과 tailnet 허용 기기 범위는 배포 전에 결정해야 한다. 개인 메모·일정·시간표의 로컬 캐시와 SQLite는 별도 암호화를 제공하는 보관함이 아니므로 OS·브라우저 프로필 접근 통제에 의존한다.
- Google 연동은 배포 후에 추가하며 실제 접근 정책은 배포 전에 확인해야 한다.
