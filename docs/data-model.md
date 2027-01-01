# 데이터 모델

이슈 #1의 데이터 모델 문서다. [모듈 경계](architecture.md)와 함께 읽는다. Todo, 링크, 메모와 시간표는 계정별로 SQLite에 저장하고, 대시보드 배치는 계정별·기기별 브라우저 저장소에 둔다. 외부 응답은 아래 목표 계약과 미확인 가정을 따른다.

## 1. 현재 상태와 규칙 충돌

| 항목 | 확인한 상태 |
|---|---|
| 기존 Todo | [`todo.go`](../cmd/server/todo.go)의 `id: int64`, `title: string`, `done: bool`. SQLite에 영속 저장한다. |
| SQLite | [`schema.sql`](../internal/store/schema.sql)을 서버가 embed해 시작할 때 적용한다. 링크도 SQLite에 저장한다. |
| 웹 | `web/` 홈페이지가 브라우저 로컬 저장소를 사용한다. 학교 연동은 검증되지 않았다. |
| 범위 | Todo는 기존 API를 유지한다. Vaultwarden은 바로가기만 제공하며 비밀번호·복구키 엔티티를 만들지 않는다. CPU·GPU·메모리 사용량과 AI 사용량도 모델에 넣지 않는다. |

계정은 요청의 tailnet 로그인으로 구분하며(`docs/architecture.md` 6절), 계정이 연결한 Google 계정의 Google Calendar `primary`를 조회하고 일정을 추가·수정·삭제한다. 일정은 SQLite에 저장하지 않는다. OAuth 클라이언트 자격 증명과 암호화 키는 서버 환경변수로만 읽고, 계정별 refresh token은 SQLite에 암호문으로만 저장한다.

## 2. 공통 계약

- JSON 필드명은 camelCase다. 기존 Todo의 필드와 API 모양은 바꾸지 않는다.
- 서버가 발급하는 Todo·메모 ID는 SQLite `INTEGER PRIMARY KEY AUTOINCREMENT`를 사용한다. 삭제한 ID를 재사용하지 않아 다른 PC의 오래된 캐시가 새 항목을 수정하지 않게 한다.
- 링크 목록과 시간표는 묶음 교체이므로 개별 항목의 영구 공개 ID를 만들지 않는다. 위젯 인스턴스 ID는 브라우저에서 만든 UUID 문자열이다.
- API의 시각은 시간대 오프셋을 포함한 RFC 3339 문자열, SQLite의 시각은 Unix 밀리초 `INTEGER`, 캐시 시각은 `Date.now()` 밀리초다.
- 날짜는 `YYYY-MM-DD`, 요일은 ISO 번호 `1`(월)~`7`(일), 시간표 시각은 `HH:MM`이며 학교 시간대 `Asia/Seoul`로 해석한다.
- 두 PC의 동시 저장은 **서버가 마지막으로 성공시킨 저장이 이긴다**. 기기 시계로 승자를 고르거나 병합하지 않는다. 메모는 섹션별, 링크·학기 시간표·시간표 설정은 묶음별로 저장한다. 배치는 기기마다 따로라 충돌하지 않는다.
- 서버를 원본으로 하는 데이터의 브라우저 캐시는 읽기용 사본이다. 서버 저장에 실패한 입력을 저장 완료로 표시하거나 다음 접속 때 자동 전송하지 않는다.

## 3. 서버 SQLite에 둘 데이터

| 엔티티 / 테이블 | 필드와 형식 | 식별·관계·저장 규칙 |
|---|---|---|
| `Account` / `users` | `id: number`, `google_sub: string`, `email: string`, `created_at: integer` | PK `id`는 자동 증가, `google_sub`는 고유하다. 계정은 `email`(tailnet 로그인, 대소문자 무시)로 찾는다. `google_sub`는 예전 Google 로그인이 만든 계정이면 그 Google 계정 id, tailnet 로그인으로 만든 계정이면 `tailscale:<로그인>`이다. API에는 `id`·`email`만 반환한다. |
| Google 토큰 / `google_tokens` | `user_id: integer`, `refresh_token: BLOB`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제한다. 토큰은 AES-256-GCM의 `nonce(12바이트) + ciphertext`로 저장하며 계정 ID를 추가 인증 데이터에 결합한다. |
| `Todo` / `todos` | `id: number`, `title: string`, `done: boolean`, 내부 `user_id: integer \| null` | PK `id`, `(user_id)` 인덱스. eclass 할 일과 별개의 수동 할 일이다. |
| `Link` / `links` | `title: string`, `url: string`, `home: boolean`, `icon: string`(DB `icon BLOB \| null`), 내부 `id: integer`, `user_id: integer \| null`, `position: integer` | 내부 PK `id`는 API에 내보내지 않으며 `(user_id, position)`은 고유하다. 시작화면·대시보드는 로그인한 계정의 같은 목록을 사용한다. 해당 계정 목록 전체를 트랜잭션으로 교체한다. `home`(메인화면 바로가기)이 `true`인 링크만 시작화면에 바로가기로 보이고, 대시보드 링크 위젯은 전부 보인다. DB는 `0`/`1`이며 기본값 `1`이라 열이 생기기 전 링크와 `home`을 빼고 보낸 링크도 시작화면에 남는다. `icon`은 직접 고른 아이콘의 `data:` URL이고 `''`이면 사이트 파비콘을 쓴다. DB에는 이미지 바이트만 두고(`NULL`이 사이트 파비콘) 응답 때 내용으로 형식을 판별해 `data:` URL로 만든다. 받는 것은 PNG·JPEG·GIF·WebP·ICO·BMP 래스터 이미지이며 디코딩한 크기 64KiB까지, 선언한 형식과 내용이 같아야 한다(SVG는 받지 않는다). 웹은 이미지를 긴 변 96px 이하의 정사각 PNG로 줄여 보낸다. 아이콘은 행에 붙어 있어 링크를 지우면 함께 지워진다. `icon`을 빼고(또는 `null`로) 보낸 링크는 지금 저장된 같은 주소 링크의 아이콘을 유지한다(아이콘을 모르는 예전 화면이 순서를 바꿔도 아이콘이 남는다). 열은 시작 때 `ALTER TABLE links ADD COLUMN icon BLOB`로 추가되며 되돌릴 때는 `ALTER TABLE links DROP COLUMN icon`. `monitor: boolean`(DB `0`/`1`, 기본값 `1`)이 `true`인 링크는 서버가 주기적으로 접속해 링크 위젯의 상태 점(`LinkStatus`)을 만든다. `monitor`를 빼고 보낸 링크와 열이 생기기 전 링크는 확인 대상이다. 열은 시작 때 `ALTER TABLE links ADD COLUMN monitor INTEGER NOT NULL DEFAULT 1 CHECK (monitor IN (0, 1))`로 추가되며 되돌릴 때는 `ALTER TABLE links DROP COLUMN monitor`. |
| `MemoSection` / `memo_sections` | `id: number`, `name: string`, `body: string`, `position: number`, `updatedAt: string`, 내부 `user_id: integer \| null` | PK `id`, `(user_id)` 인덱스. 섹션 하나에 이름·평문 본문 하나. 계정별 `position`은 0부터 시작하며 목록은 이 순서다. `updated_at`은 서버가 기록한다. |
| `TimetableEntry` / `timetable_entries` | `course: string`, `day: 1..7`, `start: string`, `end: string`, `room: string`, `professor: string`, `subjectCode: string`, `section: string`, 내부 `user_id: integer \| null` | 내부 PK `id`, 묶음 키 `semester: string`. `(user_id, semester)` 인덱스. 한 행은 수업 하나의 요일별 시간 구간이며 같은 수업이 여러 행일 수 있다. `subjectCode`(열 `subject_code`, FOR-S 과목코드 6자리 숫자)와 `section`(열 `section`, 강좌번호 5자리 숫자)은 가져온 수강신청확인서 값만 들어가며, 직접 추가한 수업과 이 열이 생기기 전에 저장한 수업은 빈 문자열이다. |
| `TimetableSettings` / `timetable_settings` | `semester: string \| null`, `eclassCourses: {학기: {과목명: ID}}`, 내부 `user_id: integer`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제한다. 표시 학기와 eclass 연결을 계정당 한 문서로 저장하여 모든 기기에서 공유한다. `semester`는 nullable TEXT, `eclass_courses`는 JSON TEXT(기본 `{}`), `updated_at`은 서버가 기록하는 Unix 밀리초다. 미저장 API 응답은 `{"semester":null,"eclassCourses":{}}`다. |
| `Theme` / `themes` | `mode: 'dark' \| 'light'`, `hue: number`(0–359 정수), `accent: string`(`#rrggbb` 소문자), `background: 'sky' \| 'plain'`, `contrast: number`(0–100 정수), 내부 `user_id: integer`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제한다. 계정의 색 테마를 한 행으로 저장하여 모든 기기에서 공유한다. 서버는 형식만 확인하고 색은 웹(`web/src/theme/theme.ts`)이 만든다: 배경·면·글자색은 `hue`로 물들이고, 글자색·강조색·상태색은 화면의 면 위에서 대비 4.5:1(`contrast` 100이면 7:1)에 닿을 때까지 밝기만 옮긴다. 밝은 모드는 `background`와 관계없이 단색 배경이다. 미저장 API 응답은 `null`(기본 테마 '밤하늘')이다. |
| `ContestMark` / `contest_marks` | `id: string`(열 `contest_id`), `status: 'interested' \| 'applied' \| 'hidden'`, `updatedAt: number`(열 `updated_at`), `title: string`, `url: string`, `end: string \| null`(열 `end_at`), 내부 `user_id: integer` | PK `(user_id, contest_id)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 계정이 공모전(`Hackathon.id` = `<출처>:<상위 id>`)에 단 관심·지원함·숨김 표시다. `id`는 `^[a-z]{2,20}:.+$`이고 600바이트 이하, 계정당 최대 2000개, `updated_at`은 서버가 기록하는 Unix 밀리초다. `title`(500자 이하)·`url`(https, 1000바이트 이하)·`end`(`Hackathon.end` 형식)는 표시할 때의 공모전으로, 공모전이 끝나거나 목록에서 빠져도 관심·지원함 보기에 남기려고 저장한다. 나중에 추가되어 맨 뒤 열이며 그 전에 저장된 표시는 `''`·`null`이다. 빈 값이나 빠진 값으로 다시 저장하면 전에 저장한 값을 그대로 둔다(예전 화면이 보낸 표시가 저장된 공모전을 지우지 않게). 저장할 때마다 365일이 지난 그 계정의 표시를 지운다. 합쳐진 항목은 대표 id나 `others`의 id 중 어느 것에 달린 표시도 그 항목의 것으로 본다. |
| 공모전 추적 / `contest_seen` | `contest_id: string`, `first_seen: integer`, `last_seen: integer`, `end_at: string`, `prev_end_at: string \| null`, `end_changed_at: integer \| null` | PK `contest_id`. 계정과 무관한 서버의 기록이다. 출처를 새로 받아 올 때마다 항목을 UPSERT하며, 그 출처를 처음 추적할 때 이미 있던 항목은 `first_seen = 0`이다. `end_at`이 바뀌면 이전 값을 `prev_end_at`에, 바뀐 시각을 `end_changed_at`에 남긴다. `last_seen`이 60일 지난 행은 지운다. `Hackathon.addedAt`·`previousEnd`의 원본이다. |
| 공모전 하네스 자료 / `harness_export` | `id: 1`, `snapshot: string \| null`(검사를 통과한 마지막 하네스 내보내기를 camelCase JSON으로 다시 쓴 것), `pulled_at: integer \| null`, `attempted_at: integer`, `error: string \| null`, `failing_since: integer \| null`, `failure_told: 0 \| 1` | 한 행. 5분마다 받기를 할 때마다 `attempted_at`을 바꾼다. 받기가 실패하면 `snapshot`·`pulled_at`은 그대로 두고 `error`에 실패 코드, `failing_since`에 연속 실패의 첫 시각을 적는다. `failure_told`는 그 연속 실패를 디스코드에 알렸는지이며 다음 성공에서 0이 된다 |
| 공모전 하네스 상태 / `harness_states` | `contest_id: string`, `state: string`, `since: integer` | PK `contest_id`. 마지막 하네스 자료의 공모전마다 하나. `since`는 대시보드가 그 상태를 처음 본 시각(연동을 켠 첫 자료에 이미 있던 공모전은 그 받은 시각). 자료에서 빠진 공모전의 행은 지운다 |
| 공모전 VM 상태 / `harness_host` | `id: 1`, `reading: string`, `received_at: integer` | 한 행. 공모전 하네스 자료(오류 자료 포함)에 실려 온 마지막 VM 상태(`host`)를 검사한 뒤 camelCase JSON(`shared.VMHost`: `uptimeSeconds`, `cpu: { cores, total, idle, percent, load }`, `memory: { total, available, swapTotal, swapFree }`, `disk: { total, free, available }`, `container: { state, health, startedAt }`, 부분마다 `null` 가능)으로 다시 쓴 것과 그 받기의 시각. `percent`는 앞 행과의 CPU 누적 시간 차이로 저장할 때 채운다(앞 행이 15분보다 오래됐거나 누적 시간이 줄었으면 `null`). 받기마다 덮어쓴다 |
| 공모전 VM 기록 / `harness_host_samples` | `at: integer`, `reading: string` | PK `at`. `harness_host`에 저장한 VM 상태마다 한 행(같은 JSON), 약 5분 간격. 서버 상태 화면 oracle 탭의 24시간 그래프(`GET /api/server-status/vm/history`)가 읽고, 저장할 때 7일보다 오래된 행을 지운다 |
| 공모전 명령 / `harness_commands` | `request_id`(UUID 기본키), `contest_id`, `created_at`·`finished_at`(시작·완료 밀리초), `action`(행동, 기존 기록은 null), `payload`(요청 JSON의 SHA-256 해시), `result`(응답 JSON 또는 null) | SSH 호출 전에 요청을 기록하고 같은 번호를 다시 받으면 저장한 결과를 돌려준다. |
| 공모전 스레드 / `contest_threads` | `contest_id`(기본키), `thread_id`(고유), `nonce`, `controls`(버튼 목록) | 스레드 생성 전에 시작 메시지 ID를 `thread_id`에 저장한다(Discord에서 두 ID는 같다). 생성 확인 전에는 nonce가 비어 있다. 스레드와 최신 행동을 보관하며 이전 알림의 버튼은 만료된다. 공모전이 `skipped`·`rejected`·`duplicate`·`closed`·`submitted`가 되어 스레드를 닫을 때 마지막 줄을 쓰면 `nonce`를 `closing`으로 바꾸고, 보관이 되면(또는 404·403) 행을 지운다(다시 알릴 일이 생기면 새 스레드를 연다). gateway가 켜져 있으면 소유자의 글이 닫는 중이 아닌 이 표의 스레드에 쓰였을 때만 그 공모전에 전달한다. |
| 공모전 진행 선택 / `contest_approvals` | `contest_id: string`, `approved_at: integer` | PK `contest_id`. 진행 탭 '게이트 통과'에서 소유자가 **진행**으로 고른 공모전(`internal/hackathons/harness_launch.go`). 행이 없으면 보류다. 저장된 자료에서 그 공모전이 게이트 통과(`gate_pass`)가 아니게 되면 받기를 저장할 때 지운다. 계정과 무관하다(소유자만 고친다) |
| 공모전 세션 답변 / `harness_replies` | `contest_id: string`, `run_id: string`, `sent: integer`, `updated_at: integer` | PK `contest_id`. 공모전 스레드에 보낸 세션의 마지막 답(`internal/hackathons/harness_replies.go`): 내보내기 `last_reply`의 `run_id`와 그 답의 메시지 중 보낸 수. 다 보냈으면 메시지 수와 같다. 처음 보는 공모전의 답이 30분보다 오래됐으면 보내지 않고 다 보낸 것으로 적는다. 받기를 저장할 때 자료에 없는 공모전의 행은 지운다 |
| 공모전 주간 알림 / `harness_weekly` | `round_id: string`, `sent_at: integer` | PK `round_id`. 공모전 채널에 보낸 하네스의 주간 회차(`internal/hackathons/harness_weekly.go`): 내보내기 `weekly.id`와 보낸 시각(밀리초). Discord가 메시지를 받은 뒤에만 행이 생기므로, 행이 없는 회차는 다음 받기에서 다시 보낸다. 지우지 않는다(일주일에 한 행) |
| 공모전 최종 파일 / `harness_finals` | `contest_id: string`, `sha256: string`, `announced: 0 \| 1`, `posted_at: integer` | PK `(contest_id, sha256)`. 제출 승인 대기 공모전의 최종 PDF 중 공모전 스레드에 보낸 것(`internal/hackathons/harness_finals.go`): 내보내기 `final_files`의 `sha256`. 첨부로 보냈거나(`DISCORD_CONTEST_FINAL_ATTACH=1`) 대시보드 링크 안내로 알렸으면 행이 생기고(목록의 모든 해시에 행이 있어야 제출 승인 버튼이 붙는다), 그 뒤 파일 목록과 버튼 메시지가 나가면 `announced`가 1이 된다. 같은 해시는 다시 보내지 않는다. PDF 내용은 저장하지 않는다. 받기를 저장할 때 자료에 없는 공모전의 행은 지운다 |
| 공모전 자동 시작 / `contest_autostart` | `id: 1`, `enabled: 0\|1`, `stopped_code`·`launched_id: string \| null`, `stopped_at`·`launched_at: integer \| null` | 한 행, 소유자가 처음 켜거나 끌 때 생긴다. `stopped_code`·`stopped_at`: 자동 시작을 끈 명령 결과 코드와 시각(소유자가 켜거나 끄면 비운다). `launched_id`·`launched_at`: 하네스가 받아들인 마지막 자동 시작. 그 공모전이 시작 전부터 게이트 통과로 남아 있는 동안 다음 시작을 기다린다 |
| 디스코드 패널 / `discord_panels` | `bot: string`, `channel_id: string`, `message_id: string`, `view: string` | PK `bot`(지금은 `contest` 하나). 공모전 봇이 채널에 두고 고쳐 쓰는 패널 메시지(`internal/discord/panel.go`). 처음 올리거나 지워져서(404) 다시 올릴 때 `channel_id`·`message_id`를 바꿔 적고, 소유자가 보기 버튼(`progress`·`attention`·`soon`·`passed`)을 누르면 `view`를 바꾼다. 서버가 시작할 때 읽으며, `channel_id`가 지금 채널 설정과 다르면 그 메시지는 두고 새 채널에 새 패널을 올린다. 계정과 무관하다 |
| Microsoft 토큰 / `microsoft_tokens` | `user_id: integer`, `refresh_token: BLOB`, `updated_at: integer` | PK·FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 메일 위젯의 Microsoft Graph `Mail.Read` 동의. `google_tokens`와 같은 `nonce(12바이트) + ciphertext`이며 추가 인증 데이터는 `microsoft_tokens:<user_id>`다. Microsoft가 refresh token을 새로 주면 교체하고, `invalid_grant`이거나 복호화할 수 없으면 행을 지운다. |
| Gmail 토큰 / `gmail_tokens` | `user_id: integer`, `google_sub: string`, `email: string`, `refresh_token: BLOB`, `created_at: integer`, `updated_at: integer` | PK `(user_id, google_sub)`, FK `user_id → users.id`, 계정 삭제 시 함께 삭제. 메일 위젯이 연결한 Gmail(로그인 계정과 무관한 Google 계정 포함)의 `gmail.readonly` 동의(그 전에 연결한 행은 `gmail.metadata`). 계정당 5개까지. 같은 Gmail을 다시 연결하면 토큰·이메일을 교체한다. 암호문 형식은 `google_tokens`와 같고 추가 인증 데이터는 `gmail_tokens:<user_id>:<google_sub>`다. `invalid_grant`이거나 복호화할 수 없으면 행을 지운다. |
| 서버 상태 샘플 / `server_samples` | `at: integer`, `cpu: real \| null`, `memory: real \| null`, `disk: real \| null`, `gpu: real \| null`, `gpu_memory: real \| null` | PK `at`(Unix 밀리초). 계정과 무관한 서버의 기록이다(`internal/serverstatus`). 서버가 1분마다 한 행을 넣으며 값은 퍼센트(소수 첫째 자리), `disk`는 가장 찬 디스크, `gpu`는 그래픽카드 사용률의 1분 평균, `gpu_memory`는 그 전용 메모리, 읽지 못한 값(그래픽카드가 없는 컴퓨터 포함)은 `NULL`. 시작 직후 첫 기준 읽기(CPU 평균을 모름)는 넣지 않는다. 넣을 때마다 7일 지난 행을 지운다. `ServerSample`의 원본이다. |
| 서버 백업 / `server_backup` | `id: 1`, `succeeded_at: integer \| null`, `failed_at: integer \| null` | PK `id`(한 행). 서버 백업이 마지막으로 성공한 때와 실패한 때(끝난 시각, Unix 밀리초). systemd가 재부팅하면 잊는 값이라 남긴다. 새 실행이 끝난 것을 읽을 때만 고친다. `ServerBackup`의 원본이다. |
| 서비스 상태 변화 / `server_unit_changes` | `id: integer`, `unit: string`, `at: integer`, `up: 0 \| 1`, `state: string` | PK `id`, `(unit, id)` 인덱스. `unit`은 `DASHBOARD_STATUS_UNITS` 항목에서 이름표를 뺀 것(`web.service`, `user:tunnel`, `user:pods/notes`, `podman:pods/blog`, `proc:vault`). 감시 서비스를 처음 본 때와 켜짐↔꺼짐이 바뀐 때마다 한 행이며, `at`은 systemd가 아는 바뀐 시각(`StateChangeTimestamp`, 컨테이너는 마지막 시작·종료 시각, 마지막 기록보다 뒤일 때)이고 없으면 그 읽기의 시각이다. 읽지 못한 때(systemctl 실패, 상태 보고 없음)는 변화로 치지 않는다. 넣을 때마다 90일 지난 행을 지우되 서비스마다 마지막 행은 남긴다. `ServerUnit.changedAt`의 원본이고, 다음 알림 기능이 이 변화를 쓴다. |
| `CustomApi` / `custom_apis` | `id: number`, `title: string`(1~80자), `url: string`(http·https, 계정 정보 없이, 2048자까지), `headers: CustomApiHeader[] { name, hint }`(DB `headers BLOB`), `template: CustomApiTemplate { list: string, fields: { label, path }[], limit: 1..50 }`(DB `template` JSON 문자열), `ttlSeconds: 30..86400`(열 `ttl_seconds`), `updatedAt: number`(열 `updated_at`), 내부 `user_id: integer` | PK `id`(AUTOINCREMENT), FK `user_id → users.id`, 계정 삭제 시 함께 삭제, 계정당 50개까지. 사용자 API 위젯의 출처(`internal/customapi`). 헤더는 `[{name, value}]` JSON을 `google_tokens`와 같은 AES-256-GCM `nonce(12바이트) + ciphertext`로 저장하고 추가 인증 데이터에 `custom_apis:<user_id>:<id>`를 결합한다. API는 헤더 값을 돌려주지 않고 `hint`(`••••`와 12자 이상인 값의 마지막 4자)만 준다. 저장할 때 값이 없는 헤더는 같은 이름으로 저장된 값을 유지하되, 주소의 scheme·호스트가 바뀌면 값을 다시 받는다. 위젯 인스턴스는 `config.apiId`로 출처를 가리킨다 |

- 모든 계정 자료 조회·수정은 요청의 tailnet 로그인으로 정한 계정으로 한정한다. 예전 Google 로그인의 `sessions` 표는 서버가 시작할 때 지운다. `todos`·`links`·`memo_sections`·`timetable_entries`의 `user_id`는 `users.id`를 참조하며 계정 삭제 시 함께 삭제한다. `NULL`인 계정 도입 전 자료는 DB에 남지만 어떤 계정에도 자동 귀속되지 않고 API에 표시되지 않는다. 이미 귀속된 자료는 변경하지 않는다.
- 링크는 비밀값을 포함하지 않는 `http`/`https` 바로가기다. Vaultwarden 로그인 정보, 토큰 포함 URL, 검색어 기록을 저장하지 않는다.
- 메모 생성 시 빈 본문으로 맨 뒤에 추가한다. 이동·삭제 시 순서를 다시 매긴다. 섹션 수정과 순서 변경은 한 트랜잭션으로 처리한다.
- 배치 문서(`DashboardPages`, 예전 형식 `DashboardLayout`)는 브라우저 저장소에만 둔다(4절 `dashboard:layout:<accountId>`). 계정별·기기별로 페이지·위젯 구성·위치·기기별 위젯 설정(`config`: 달력 보기, 식단 학사 등)이 따로이며 서버에 올리지 않는다. 시간표 표시 학기와 eclass 과목 연결은 배치가 아니라 서버의 계정별 `TimetableSettings`에 저장한다. 형식이 맞지 않는 배치 저장값은 버리고 기본 배치를 쓴다.
- 학기 묶음은 API·웹 클라이언트에서 `Timetable { semester, entries }`로 다룬다. 서버의 학기별 GET/PUT 본문은 `TimetableEntry[]`이며 학기는 경로에 있다.
- **가정:** 학기는 `{연도}-{1|2|summer|winter}`(예: `2026-2`)로 정규화한다. FOR-S 원래 코드·교시·분반·복수 요일의 변환 가능성은 확인하지 않았다. 실패한 수집을 빈 시간표로 저장하지 않는다.
- 별도 과목 마스터 테이블은 만들지 않는다. 시간표 과목의 eclass 강의실 ID는 과목 이름이 아니라 저장된 `subjectCode`·`section`으로 계산하며(`A`+연도+학기 숫자+과목코드+강좌번호), 계정 설정 `eclassCourses`의 직접 연결이 우선한다. `eclassCourses`에는 계산값과 다른 직접 연결만 남긴다.
- 캘린더 이벤트·eclass 원문·학교 로그인 정보는 SQLite에 저장하지 않는다.
- 주식 자료는 별도 주식 서비스(Eno74/stocks)에 있다. 대시보드 SQLite에는 주식 표가 없다(새 DB). 예전 DB에 남은 주식 표는 아래 '주식 표 정리'를 본다.

### 공모전 러너 표 정리 (소유자 승인 후 실행)

기존 DB에는 사용을 종료한 표가 남는다. 소유자가 백업을 확인하고 기존 브리프와 실행 기록을 삭제하기로 결정하면 다음 SQL을 수동으로 실행한다.

```sql
BEGIN;
DROP TABLE IF EXISTS contest_briefs;
DROP TABLE IF EXISTS runner_status;
DROP TABLE IF EXISTS runner_runs;
COMMIT;
```

### 주식 표 정리 (소유자 승인 후 실행)

주식 기능을 주식 서비스로 옮기면서(#104) 대시보드 서버는 아래 표를 만들지도, 읽거나 쓰지도 않는다. `schema.sql`에서 정의만 뺐으므로 그 전부터 쓰던 운영 DB(`DASHBOARD_DB`)에는 표와 행이 그대로 남아 있고, **하루 한 번 자동 백업(`DASHBOARD_BACKUP_DIR`, 최근 5개)에도 계속 들어간다.** 여기에는 계정이 예전에 저장한 증권사 키의 암호문(`stock_broker_links.credentials`, 키 `DASHBOARD_BROKER_KEY`)과 계정별 관심 종목·등급도 있다. 지우면 되돌릴 수 없으므로 소유자가 승인한 뒤에만 아래 절차를 손으로 실행한다. 서버 코드는 표를 지우지 않는다.

지울 표 20개(인덱스 `stock_accounts_user`·`stock_trades_account`는 표와 함께 지워진다):

| 묶음 | 표 |
|---|---|
| 계정별 | `stock_watchlist`, `stock_grades`, `stock_grade_builds`, `stock_grade_archive` |
| 거둬들인 기능(보관만 하던 것) | `stock_accounts`, `stock_trades`, `stock_rules`, `stock_broker_links` |
| 시장 자료 수집 기록 | `stock_daily_candles`, `stock_event_fetches`, `stock_disclosure_fetches`, `stock_consensus`, `stock_consensus_brokers`, `stock_consensus_changes`, `stock_fundamentals`, `stock_flows`, `stock_short_volume`, `stock_news`, `market_series`, `market_sentiment` |

절차:

1. 주식 서비스가 필요한 자료(관심 종목 등)를 이미 가져갔는지 주식 서비스 문서로 확인한다.
2. 대시보드를 멈추고(`sudo systemctl stop dashboard`) DB를 자동 백업 폴더 **밖**에 따로 보관한다. 자동 백업은 5개만 남기므로 그 안의 사본은 며칠 뒤 사라진다. `sqlite3`가 있으면 `sqlite3 <DB 파일> ".backup '<보관 경로>/dashboard-before-stock-drop.db'"`, 없으면 멈춘 상태에서 DB 파일과 옆의 `-wal`·`-shm` 파일을 함께 복사한다.
3. 같은 DB에 한 트랜잭션으로 지운다(참조하는 표를 먼저):

   ```sql
   PRAGMA foreign_keys = ON;
   BEGIN;
   DROP TABLE IF EXISTS stock_consensus_changes;
   DROP TABLE IF EXISTS stock_consensus_brokers;
   DROP TABLE IF EXISTS stock_consensus;
   DROP TABLE IF EXISTS stock_trades;
   DROP TABLE IF EXISTS stock_accounts;
   DROP TABLE IF EXISTS stock_rules;
   DROP TABLE IF EXISTS stock_broker_links;
   DROP TABLE IF EXISTS stock_watchlist;
   DROP TABLE IF EXISTS stock_grades;
   DROP TABLE IF EXISTS stock_grade_builds;
   DROP TABLE IF EXISTS stock_grade_archive;
   DROP TABLE IF EXISTS stock_daily_candles;
   DROP TABLE IF EXISTS stock_event_fetches;
   DROP TABLE IF EXISTS stock_disclosure_fetches;
   DROP TABLE IF EXISTS stock_fundamentals;
   DROP TABLE IF EXISTS stock_flows;
   DROP TABLE IF EXISTS stock_short_volume;
   DROP TABLE IF EXISTS stock_news;
   DROP TABLE IF EXISTS market_series;
   DROP TABLE IF EXISTS market_sentiment;
   COMMIT;
   VACUUM;
   ```

   `VACUUM`은 빈 공간을 돌려주며 DB 크기만큼의 여유 디스크가 필요하다. `SELECT name FROM sqlite_master WHERE name LIKE 'stock\_%' ESCAPE '\' OR name LIKE 'market\_%' ESCAPE '\';`가 빈 결과인지 본다.
4. 대시보드를 다시 시작하고(`sudo systemctl start dashboard`) `systemctl is-active dashboard`가 `active`인지 본다. 그 뒤 `server.env`에서 `DASHBOARD_BROKER_KEY`를 뺀다.
5. 지우기 전의 자동 백업에는 표가 남아 있다. 5일이 지나 갈려 나가기를 기다리거나 소유자가 지운다. 2의 보관본도 필요 없어지면 지운다.

### 위젯 배치의 하위 엔티티

| 엔티티 | 필드 | 제약 |
|---|---|---|
| `DashboardPages` | `version: 2`, `pages: DashboardPage[]`, `active: string` | 대시보드 페이지(탭) 문서. 페이지는 하나 이상이고 탭 순서대로 둔다. `active`는 이 기기에서 마지막으로 연 페이지의 `id`이며, 없는 `id`면 첫 페이지를 연다. 위젯 `id`는 페이지를 통틀어 유일하고, 앞 페이지에 이미 있는 위젯은 뒤 페이지에서 버린다. 마지막 페이지는 지울 수 없고, 페이지를 지우면 그 위젯도 함께 지운다. |
| `DashboardPage` | `id: string`, `name: string`, `widgets: WidgetInstance[]`, `layouts: Record<string, GridItem[]>` | 페이지 하나의 위젯과 격자. `id`는 문서 안에서 유일(새 페이지는 UUID, 예전 배치에서 온 첫 페이지는 `main`). `name`은 앞뒤 공백을 뺀 1~20자이며, 비었으면 '페이지 N'으로 보인다. 위젯을 다른 페이지로 옮기면 `config`와 구간별 크기를 그대로 가지고 그 페이지 맨 아래에 놓인다. |
| `DashboardLayout` (예전 형식) | `version: 1`, `widgets: WidgetInstance[]`, `layouts: Record<string, GridItem[]>` | 페이지 도입 전의 단일 격자 문서. 읽을 때 `id: 'main'`, `name: '기본'`인 첫 페이지로 위젯·설정·위치를 그대로 옮기며, 저장값은 처음 배치를 바꿀 때 `version: 2`로 다시 쓴다. |
| `WidgetInstance` | `id: string`, `type: string`, `config: Record<string, unknown>` | `id`는 문서 내 유일한 UUID, `type`은 등록 키. `config`에는 표시 옵션·리소스 참조만 두며 비밀값은 넣지 않는다. |
| 모든 위젯 `config`의 공통 키 | `collapsed?: true`, `showAll?: string[]` | `collapsed`는 위젯을 제목 줄만 남기고 접은 상태다. 접힌 위젯은 격자에서 한 줄 높이로 그리고 크기 조절을 막으며, 배치(`layouts`)에는 원래 높이를 그대로 둬서 펼치면 원래 크기로 돌아온다. `showAll`은 목록을 처음 몇 개만 보이다가 '더 보기'로 펼친 목록 이름(메일 `mail`, 할 일 `todos`, 공모전 `contests`, 공모전 하네스 `attention`)이다. 펼치지 않은 상태는 키를 지운다. 탭 묶음 안 위젯의 `showAll`은 그 탭의 `config`에 둔다. |
| 탭 묶음 위젯 `config` (`type: 'group'`) | `tabs: WidgetInstance[]`, `active: string` | 한 칸에 탭으로 넣은 위젯들. 각 탭은 자기 `id`·`type`·`config`를 가진 완전한 위젯이라 탭 안에서도 위젯 설정이 그대로 저장된다. `active`는 이 기기에서 마지막으로 연 탭의 `id`. 묶음 안의 묶음, 은퇴한 종류, 형식이 틀리거나 `id`가 겹친 탭은 버리고, `active`가 없거나 맞지 않으면 첫 탭을 연다. |
| `GridItem` | `i: string`, `x: number`, `y: number`, `w: number`, `h: number` | `i = WidgetInstance.id`. 좌표는 0 이상 정수, 크기는 양의 정수. 화면 너비 구간별 같은 `i`는 한 번만 등장한다. |

`layouts`의 키는 `xxl`, `xl`, `lg`, `md`, `sm` 같은 화면 너비 구간이다(격자 폭 2228px 이상 20열, 1780px 이상 16열, 1000px 이상 12열, 640px 이상 8열, 그 아래 4열). 구간별 격자 열 수는 `web/src/lib/layout.ts`(`COLS`), 최소 크기는 웹 위젯 레지스트리가, 저장된 배치가 없을 때의 기본 배치는 `web/src/lib/layoutConfig.ts`(`DASHBOARD_LAYOUT`)가 정한다. 기본 배치에는 `at`이 있는 위젯만 들어가며 `lg`는 `at`의 `x`·`y` 그대로, `md`·`sm`은 `at.order` 순서로 줄바꿈해 쌓는다. 저장된 배치에 없는 구간은 가장 넓은 저장 구간에서 만든다. 더 넓은 구간(`xl`·`xxl`)은 읽는 순서(위→아래, 왼→오른)대로 각 위젯을 크기 그대로 가장 위에 놓일 수 있는 칸에 채우고, 더 좁은 구간은 줄바꿈해 쌓는다. 그래서 이 구간이 생기기 전에 저장된 12열 배치도 겹치지 않고 16·20열에 펼쳐진다. 현재 기본 배치는 아침 확인용이다. 윗부분은 달력(왼쪽), 할 일·식단·시간표(가운데), 공모전·메일(오른쪽)이고, 그 아래에 주식·서버 상태, 코인·경제 지표·메모, 링크가 온다. 좁은 화면 순서는 공모전, 달력, 할 일, 메일, 식단, 시간표, 주식, 코인, 경제 지표, 서버 상태, 링크, 메모다. 일정 목록 위젯(`calendar`)은 기본 배치에 없고 추가 목록에만 있다. 알 수 없는 위젯 종류는 문서에서 삭제하지 않고 해당 자리만 비활성 표시한다.

### 사용 한도 (저장하지 않음)

`GET /api/quota`의 응답은 `codex`(주간), `claude5h`(5시간), `claude7d`(주간) 중 관측한 항목만 갖는다. 값은 `observedAt`·`resetsAt`(Unix 밀리초), `windowMinutes`(주간 10080, 5시간 300), `usedPercent`(0~100)다. 초기화 시각에 이르거나 관측 후 10분이 되면 `observedAt`만 남는다. 빈 항목과 실제 0%는 다르다. SQLite와 브라우저 저장소에는 넣지 않는다.

## 4. 브라우저의 로컬 설정과 캐시

브라우저 로컬 저장소는 각 프로필별 저장소이며 비밀 저장소나 동기화 DB가 아니다.

| 키 | 값 | 원본·용도 |
|---|---|---|
| `dashboard:settings` | `Settings { weatherLocation: GeoLocation \| null, hackathonFilter: HackathonFilter, statusBar: boolean, linksOnlyPages: string[] }` | 기기별 날씨 좌표(권한을 받은 현재 위치 또는 수동 입력, `null`이면 서울 37.57, 126.98의 날씨를 보인다)와 해커톤 위젯·화면이 같이 쓰는 필터, 대시보드 상단 상태 막대 표시 여부(`statusBar`, 없으면 켬), 위젯 대신 링크만 보이는 대시보드 페이지의 id 목록(`linksOnlyPages`, `DashboardPage.id`. 페이지 도입 전에 저장한 `'main'`은 예전 배치에서 온 첫 페이지의 `id`라 그 페이지의 보기로 이어지고, 페이지를 지우면 그 `id`도 뺀다. 없거나 형식이 틀리면 빈 목록). 서버에 올리지 않는다. `hackathonFilter`가 없거나 형식이 틀리면 기본값(숨긴 출처 없음, 온라인 포함, `KR:서울`·`KR:경기`·`KR:인천`, 무료만 끔, 이벤트·모집 숨김)을 쓰고, 알 수 없는 출처·형식이 틀린 장소 값은 버린다. 예전 `calendarViews`가 있으면 해당 달력 위젯의 `config.view`(`'month'`/`'agenda'`)로 옮기고, 새 배치 저장이 성공한 뒤에만 지운다. |
| `dashboard:account` | `Account { id: number, email: string } \| null` | 서버가 마지막으로 알려 준 이 기기의 계정(tailnet 로그인). 오프라인 표시용이며 서버 인증을 대신하지 않는다. |
| `dashboard:cache:links` | `Cached<Link[]>` | 서버 링크 목록. 오프라인 시작화면에서도 사용한다. |
| `dashboard:cache:linkStatus` | `Cached<LinkStatus[]>` | 계정의 확인 대상 링크의 최근 확인 결과(`GET /api/links/status`). 링크 위젯이 보이는 동안 1분마다 갱신한다. 계정 캐시다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:memo` | `Cached<MemoSection[]>` | 서버 메모 목록. 오프라인에는 마지막 저장본을 읽는다. |
| `dashboard:cache:todos` | `Cached<Todo[]>` | 서버 할 일 목록(`GET /api/todos`, id 순). 할 일 위젯이 먼저 표시하고 기기 사이 공유는 서버가 기준이다. |
| `dashboard:layout:<accountId>` | `DashboardPages` 또는 예전 `DashboardLayout` | 이 계정·기기의 대시보드 페이지·배치와 위젯 설정. 서버에 올리지 않는다. 계정 전환에도 보존한다. 예전 형식은 첫 페이지로 읽고 첫 변경 때 `DashboardPages`로 저장한다. |
| `dashboard:layout` | `DashboardLayout` | 계정 도입 전 기기 배치. 그 기기에서 처음 확인된 계정의 배치로 이전한다. 기존 계정 배치는 덮어쓰지 않으며, 계정 배치가 이미 있거나 저장에 성공했을 때만 원본을 지운다. 저장 실패 시 원본을 유지한다. 예전 서버 배치 캐시(`dashboard:cache:layout`)도 먼저 이 키로 이전한다. |
| `dashboard:cache:calendar` | `Cached<CalendarEvent[]>` | 계정이 연결한 Google 계정의 `primary` 일정. 40일 전 0시부터 60일 뒤까지(달력의 지난 날짜용). '일정' 위젯은 끝나지 않은 일정만 보인다. |
| `dashboard:cache:timetable:<semester>` | `Cached<Timetable>` | 학기별 서버 시간표. 다른 학기 위젯의 데이터·오류·갱신 시각과 분리한다. |
| `dashboard:cache:timetableSettings` | `Cached<TimetableSettings>` | 계정 공통 표시 학기·eclass 과목 연결의 읽기용 사본. 원본은 `GET/PUT /api/timetable-settings`이며 갱신 대상 이름은 `timetableSettings`다. |
| `dashboard:cache:theme` | `Cached<Theme>` | 계정 색 테마의 읽기용 사본(`null`이면 기본 테마). 원본은 `GET/PUT /api/theme`이며 갱신 대상 이름은 `theme`다. 첫 그리기 전에 이 사본으로 색을 정하므로 새로 고침해도 깜빡이지 않는다. |
| `dashboard:cache:weather` | `Cached<Weather>` | Open-Meteo 직접 조회. 위치를 바꾸면 이전 위치 캐시는 초기화한다. |
| `dashboard:cache:weatherOrigin` | `GeoLocation \| null` | 날씨 캐시의 좌표와 설정이 일치하는지 확인한다. |
| `dashboard:cache:meals:<dorm>` | `Cached<DormMenu>` | `kb`·`sunglim`·`surim`별 이번 주 식단. 각 생활관의 데이터·오류·갱신 시각을 별도로 보존한다. |
| `dashboard:cache:stocksLink` | `Cached<StocksLink>` | 주식 서비스의 주소(`GET /api/stocks-link`). 주식 위젯의 링크와 `#/stocks…` 주소를 서비스로 넘길 때 쓴다. 서버 설정이라 계정 캐시가 아니다. 형식이 맞지 않는 저장값(`url: null`인 예전 모양 포함)은 버린다. |
| `dashboard:cache:stocksSummary` | `Cached<StocksSummary>` | 주식 서비스의 요약(`GET /api/stocks-summary`, 주식 소유자만). 요약 카드가 쓴다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:serverStatus` | `Cached<ServerStatus>` | 서버 컴퓨터의 최신 상태(`GET /api/server-status`, 상태 소유자만). 서버 상태 위젯과 화면이 쓰며, 둘 중 하나가 열려 있는 동안 1분마다 갱신한다. 24시간 기록과 프로세스 목록은 캐시하지 않는다(화면이 열린 동안 메모리에만). 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:crypto` | `Cached<CryptoTicker[]>` | 화면의 코인 위젯 전체가 보여 주는 업비트 마켓의 시세를 한 번에 받은 것. 위젯마다 `config.markets`(최대 20개, 없거나 잘못되면 `KRW-BTC`·`KRW-ETH`·`KRW-XRP`)에 있는 마켓만 표시한다. 공개 시세라 계정 캐시가 아니다. |
| `dashboard:cache:githubRepos` | `Cached<GithubRepoReport[]>` | 화면의 GitHub 위젯 전체가 보여 주는 저장소의 요약을 한 번에(10개씩 나눠) 받은 것. 위젯마다 `config.repos`(`owner/name` 최대 10개, 기본은 빈 목록, 편집에서 추가)에 있는 것만 표시한다. 공개 자료라 계정 캐시가 아니다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:economy` | `Cached<EconomyIndicator[]>` | ECOS 100대 통계지표 전체. 위젯은 `config.names`(지표 이름 배열)에 있는 것만 표시하며, 없으면 이름에 `기준금리`·`원/달러`·`소비자물가지수`·`국고채`가 들어간 첫 지표를 고른다. 공개 통계라 계정 캐시가 아니다. |
| `dashboard:cache:hackathons` | `Cached<HackathonList>` | 서버가 모은 해커톤·대회 목록. 위젯과 `#/hackathons` 화면이 `settings.hackathonFilter`로 걸러 보여 주며, 캐시가 오래됐을 수 있어 끝난 항목(`end`가 지난 것)은 표시할 때 다시 뺀다. 공개 자료라 계정 캐시가 아니다. `targets`·`others`·`addedAt`·`previousEnd`가 없는 예전 모양의 저장값은 버리고 미수집으로 시작한다. |
| `dashboard:cache:contestMarks` | `Cached<ContestMark[]>` | 계정의 공모전 표시(`GET /api/contest-marks`, `updatedAt` 내림차순). 화면이 표시를 먼저 반영하고 `PUT`이 성공하면 다시 받으며, 실패하면 되돌린다. 계정 캐시다. `title`·`url`·`end`가 없는 예전 모양의 저장값은 버리고 다시 받는다. |
| `dashboard:cache:contestHarness` | `Cached<HarnessStatus>` | 서버가 받아 둔 공모전 하네스 자료(`GET /api/contest-harness`). 공모전 위젯(승인 대기·확인 필요 요약)과 공모전 화면(진행·확인 필요 탭, 탭의 개수 배지)이 같이 쓰며, 둘 중 하나가 열려 있는 동안 1분마다 갱신한다. 소유자에게만 오는 필드가 있어 계정 캐시다. 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:contests:seenAt` | `number \| null` | 이 기기의 `#/hackathons` 화면에 마지막으로 보인 목록의 `fetchedAt`, Unix 밀리초. 화면은 열 때의 값을 기준으로 `addedAt`이 이보다 큰 항목을 `새 공고`로 보이고, 목록이 보일 때마다 그 `fetchedAt`으로 올린다(내리지 않음). 새로 받기가 실패하거나 끝나기 전에 떠나면 그 뒤에 서버가 본 공고는 다음 방문에도 새 공고다. 위젯은 읽기만 한다. 서버에 올리지 않는다. |
| `dashboard:mailAccounts:<accountId>` | `MailAccount[]` | 이 계정·기기의 메일 위젯 계정 목록(표시 순서). 서버에 올리지 않으며 계정 전환에도 보존한다. `gmail`은 서버에 연결된 Gmail마다 하나(`username` = `GmailAccount.id`, 중복 없음, 5개까지), `microsoft`는 하나까지, `naver`·`imap`은 합쳐 10개까지다. 메일 화면은 열 때 `GET /api/mail/gmail`에 있는데 목록에 없는 Gmail을 추가한다. 형식이 틀린 항목은 버린다. 비밀번호를 넣지 않는다. |
| `dashboard:cache:mail:<mailAccountId>` | `Cached<MailBox>` | 메일 계정 하나의 받은편지함 요약. 계정 캐시이며 메일 계정을 삭제하면 그 키도 지운다. |
| `dashboard:cache:customApis` | `Cached<CustomApi[]>` | 계정의 사용자 API 출처 목록(`GET /api/custom-apis`, 헤더 값 없이 `hint`만). 계정 캐시이며 형식이 맞지 않는 저장값은 버린다. |
| `dashboard:cache:customApi:<id>` | `Cached<CustomApiData { fetchedAt, data }>` | 출처 하나의 마지막 JSON 응답(`GET /api/custom-apis/{id}/data`). 위젯이 보이는 동안 1분마다 갱신하며 서버가 출처의 `ttlSeconds` 동안 캐시한 응답을 준다. 계정 캐시이며 출처를 삭제하면 그 키도 지운다. |
| IndexedDB `dashboard-mail` | 저장소 `keys`: `'main' → CryptoKey`(AES-GCM 256, `extractable: false`), 저장소 `secrets`: `<mailAccountId> → { iv: Uint8Array(12), data: ArrayBuffer }` | `naver`·`imap` 앱 비밀번호의 암호문. 원문은 `POST /api/mail/imap` 직전에만 복호화한다. 메일 계정을 지우면 함께 지우고, 키가 없거나 복호화에 실패하면 그 계정은 `비밀번호를 다시 입력` 상태다. 로그아웃해도 지우지 않는다. |

`Todo`는 3절의 기존 서버 엔티티를 그대로 캐시하며 브라우저 전용 엔티티를 따로 두지 않는다. 할 일 위젯은 추가(`POST`), 완료 전환(`PATCH`), 삭제(`DELETE`)를 서버에 먼저 반영하고 성공한 뒤 `todos` 캐시를 다시 받는다.

계정이 바뀌거나 서버가 이 기기의 tailnet 로그인을 거절하면(403) 계정 캐시(`links`·`linkStatus`·`memo`·`todos`·`calendar`·`timetable`·`timetable:*`·`timetableSettings`·`stocksSummary`·`contestMarks`·`contestHarness`·`serverStatus`·`mail:*`·`customApis`·`customApi:*`·`theme`)를 지운다. 주식 화면을 주식 서비스로 옮기기 전의 캐시 키(`stocksWatchlist`·`stocksQuotes`·`stocksIndices`·`stocksEvents`·`stocksWeather`·`stocksGrades`)와 거둬들인 보유·매매 기록·내 규칙의 키(`stocksPortfolio`·`stocksTrades`·`stocksAccounts`·`stocksRules`)도 이전에 저장된 값이 남지 않게 함께 지운다. 아직 메모리에 등록되지 않은 학기 키도 삭제하고, 초기화 전에 시작한 갱신은 이후 계정 캐시에 결과나 오류를 쓰지 않는다. 날씨·식단·설정·계정별 배치·메일 계정 목록과 앱 비밀번호는 유지한다. 네트워크 실패로 로그인 상태를 확인할 수 없을 때는 저장된 계정과 캐시를 유지한다.

기존 위젯 `config.semester`·`config.eclassCourses`는 계정 설정을 조회한 뒤에만 이전한다. 계정 설정이 비어 있으면 유효한 기기 설정을 서버에 저장하고 갱신한 뒤 배치에서 옛 키를 지운다. 계정 설정이 이미 있으면 서버 값을 우선하고 옛 키만 지운다. 저장 실패 시 옛 설정을 유지한다.

기존 단일 시간표·식단 캐시는 그 값의 학기·생활관 키로 이전한다. 저장 실패 시 유효한 원본은 남겨 재시도할 수 있게 한다. 자동 갱신은 계정의 시간표 표시 학기, 현재 배치의 식단 대상, 화면에 마운트된 위젯의 명시적 대상을 합쳐 중복을 제거한다. 아직 배치를 저장하지 않은 기본 위젯과 최초 조회가 실패한 대상도 재시도한다.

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
| `CalendarEventInput` | `title: string`, `start: string`, `end: string`, `allDay: boolean`, `location: string` | `POST /api/calendar/events`·`PATCH /api/calendar/events/{id}` 본문. 시간 형식은 `CalendarEvent`와 같고(종일 `end`는 포함하지 않는 날), 웹은 시간 일정을 브라우저 시간대 오프셋이 붙은 RFC 3339로 보낸다. 빈 `location`은 장소를 지운다. 수정은 이 다섯 값만 바꾼다. |
| `DormMenu` | `dorm: 'kb' \| 'sunglim' \| 'surim'`, `week: string`, `days: DormMenuDay[]` | 생활관(KB·성림·수림학사) 한 곳의 한 주 식단. `week`는 사이트 표기(예: `2026년 11월 2주`). 서버가 `GET /api/meals`로 조회해 주며 SQLite에 저장하지 않는다. 브라우저 캐시 키는 `meals`. |
| `DormMenuDay` | `date: string`, `breakfast: string[]`, `lunch: string[]`, `dinner: string[]` | `date`는 `YYYY-MM-DD`, 월요일부터 일요일 순. 메뉴는 사이트의 쉼표 구분 항목이며 비어 있으면 `[]`. |
| `CryptoTicker` | `market: string`, `price: number`, `previousClose: number`, `change: number`, `changeRate: number`, `tradeValue24h: number`, `at: string` | 업비트 마켓(`KRW-BTC`처럼 기준 통화가 앞, `^(KRW\|BTC\|USDT)-[A-Z0-9]{1,15}$`)의 최근 체결. 등락은 전일 종가(한국 시각 0시) 대비이고 `changeRate`는 퍼센트, 금액은 기준 통화 단위, `at`은 RFC 3339 체결 시각이다. |
| `EconomyIndicator` | `category: string`, `name: string`, `value: number \| null`, `unit: string`, `period: string` | ECOS `KeyStatisticList` 한 행. 이름으로 식별한다. 값이 비었거나 숫자가 아니면 `null`, `period`는 ECOS 주기 그대로(`YYYY`·`YYYYQn`·`YYYYMM`·`YYYYMMDD`)다. |
| `GithubRepoReport` | `repo: string`, `summary: GithubRepoSummary \| null`, `fetchedAt: number`, `error: '' \| 'not_found' \| 'rate_limited' \| 'upstream'` | `GET /api/github/repos`의 저장소 하나(`web/src/github/model.ts`). `repo`는 요청한 `owner/name` 그대로, `summary`는 마지막으로 받은 요약(없으면 `null`), `fetchedAt`은 그 Unix 밀리초(없으면 `0`), `error`는 최근 받기의 결과. 서버 메모리에만 있고 SQLite에 저장하지 않는다. |
| `GithubRepoSummary` | `name: string`, `url: string`, `description: string`, `openIssues: number`, `openPulls: number`, `release: { tag, name, url, publishedAt } \| null`, `commits: { sha, message, author, url, at }[]` | `name`은 GitHub의 표기(`full_name`). `openIssues`는 PR을 뺀 열린 이슈, `release`는 최신 정식 릴리스(초안·사전 릴리스 제외, 없으면 `null`), `commits`는 기본 브랜치의 최근 커밋 최대 5개(메시지 첫 줄 200자, 작성자는 GitHub 로그인 또는 git 이름). 시각은 RFC 3339, 주소는 `https://github.com/…` 또는 빈 문자열. |
| `LinkStatus` | `url: string`, `up: boolean`, `code: number`, `error: '' \| 'timeout' \| 'dns' \| 'refused' \| 'tls' \| 'network'`, `ms: number`, `checkedAt: number` | 서버가 확인 대상 링크 주소(`monitor`)를 마지막으로 확인한 결과(`web/src/lib/model.ts`). 서버 메모리에만 있고 SQLite에 저장하지 않는다. `up`은 상태 코드가 400 미만이거나 401·403·429(로그인·요청 제한 뒤에 살아 있음)일 때 `true`다. `code`는 HTTP 상태(응답이 없으면 `0`, 그때 `error`가 이유), `ms`는 응답 헤더까지(또는 실패까지) 걸린 밀리초, `checkedAt`은 Unix 밀리초다. 위젯은 15분보다 오래된 결과를 회색으로 보인다. |
| `StocksLink` | `url: string` | 주식 서비스의 origin(`https://…`, 경로 없음, `web/src/stockslink/model.ts`). |
| `StocksSummary` | `asOf: string \| null`, `weather: 'clear' \| 'partly' \| 'rain' \| null`, `items: StocksSummaryItem[]` | 주식 서비스 `GET /api/summary`의 계약 필드(서비스 `docs/design.md` 7절). `asOf`는 가장 늦은 수치의 ISO 8601 시각, 없으면 `null`. `items`는 소유자 관심 종목 순서대로 최대 20개. |
| `StocksSummaryItem` | `symbol: string`, `name: string`, `currency: 'KRW' \| 'USD'`, `price: number \| null`, `changeRate: number \| null`, `grade: number \| null` | 요약의 한 종목. `changeRate`는 퍼센트(1.71 = +1.71%), `grade`는 −2…2. 모르는 값은 0이 아니라 `null`이고 카드는 `—`로 그린다. 서비스에 시세 키가 없으면 `name`이 종목 코드와 같을 수 있다. |
| `ServerStatus` | `at: number`, `level: 'ok' \| 'warn' \| 'problem'`, `reasons: StatusReason[]`, `thresholds: StatusThresholds`, `uptimeSeconds: number \| null`, `cpu: { percent: number \| null, cores: number[], load: [number, number, number] \| null }`, `memory: { total, used, percent, swapTotal, swapUsed } \| null`, `gpu: { name, percent: number \| null, celsius: number \| null, memory: { total, used, percent, borrowed: number \| null } \| null } \| null`, `disks: { mount, total, used, percent }[]`, `network: { name, rxRate: number \| null, txRate: number \| null, rxTotal, txTotal }[]`, `temperatures: { name, celsius }[]`, `units: ServerUnit[]`, `reporters: { account: string, answered: boolean }[]`, `backup: ServerBackup \| null`, `unavailable: string[]` | `GET /api/server-status`(`web/src/serverstatus/model.ts`). 시각은 Unix 밀리초, 크기는 바이트, 속도는 초당 바이트, 비율은 퍼센트(0–100). `gpu`는 그래픽카드가 없거나 값을 하나도 못 읽으면 `null`이고, 읽지 못한 값만 `null`이다. `gpu.name`은 모델(모르면 빈 문자열), `gpu.percent`는 직전 읽기 뒤의 평균 사용률, `gpu.memory`는 전용 메모리(VRAM)이고 `borrowed`는 시스템 메모리에서 빌린 양(GTT, `memory.used`에 이미 포함)이다. CPU·네트워크는 직전 읽기(1분)의 평균이라 서버 시작 직후에는 `null`이다. `memory.used`는 MemTotal − MemAvailable, 디스크는 `/dev/`의 실제 파일 시스템을 장치마다 한 번(df처럼 used / (used + 사용자가 쓸 수 있는 남은 공간)), 네트워크는 루프백과 트래픽이 없던 인터페이스를 뺀다. 온도는 hwmon의 `<칩> <라벨>`. `reporters`는 감시 서비스를 상태 보고(`deploy/status-report`)로 읽는 다른 계정과 이번 읽기에 답했는지(`ServerReporter`)다. `unavailable`은 읽지 못한 부분(`uptime`·`cpu`·`load`·`memory`·`disks`·`network`·`temperatures`·`units`·`backup`·`processes`)이다. `backup`은 백업 유닛이 없는 컴퓨터에서 `null`이다. |
| `StatusReason` | `level: 'warn' \| 'problem'`, `metric: 'cpu' \| 'memory' \| 'disk' \| 'temperature' \| 'unit' \| 'unit-run' \| 'unit-unknown' \| 'report' \| 'backup' \| 'load' \| 'process' \| 'orca' \| 'stale'`, `name: string`, `value: number \| null`, `limit: number \| null` | 판정이 정상이 아닌 이유 하나. 판정은 서버의 `serverstatus.Judge` 한 곳에서 한다: 값이 `warn` 이상이면 주의, `problem` 이상이면 문제, 감시 서비스가 꺼지면(`unit`) 문제, 타이머가 띄운 서비스가 마지막 실행에 실패했으면(`unit-run`) 주의, 서비스를 읽지 못했으면(`unit-unknown`) 주의, 다른 계정의 상태 보고가 답하지 않았으면(`report`) 문제, 마지막 백업 성공이 36시간을 넘었으면(`backup`, `value`·`limit`은 시간) 주의, 1분 부하가 32를 넘은 채 10분 이어졌으면(`load`) 문제, 프로세스 하나의 상주 메모리가 기준을 넘었으면(`process`, `name`은 `이름 (PID 번호, 계정)`, `value`·`limit`은 바이트) 문제, Orca가 3번 연속 응답하지 않았으면(`orca`) 문제. 전체 판정은 가장 나쁜 이유다. `name`은 마운트·센서·서비스 이름 또는 계정(`report`)(CPU·메모리·부하·Orca는 `''`), `value`·`limit`은 값과 넘은 기준(서비스·계정·Orca는 `null`). `stale`은 공모전 VM(`VmStatus`)에만 있다: 마지막 수신이 오래됨, `value`·`limit`은 분(받은 적이 없으면 `null`). |
| `StatusThresholds` | `cpu`·`memory`·`disk`·`temperature`: `{ warn: number, problem: number }` | 판정 기준. 퍼센트, 온도는 °C. 기본값 CPU·메모리·디스크 85·95, 온도 80·90이며 `DASHBOARD_STATUS_CPU` 등으로 바꾼다. |
| `ServerBackup` | `result: 'success' \| 'failed' \| 'running' \| 'none'`, `startedAt`·`succeededAt`·`failedAt`·`nextAt: number \| null` | 서버 백업. `result`는 마지막 실행의 결과이고 실행한 기록이 없으면 `none`. `startedAt`은 진행 중인 실행의 시작, `succeededAt`·`failedAt`은 `server_backup`의 시각, `nextAt`은 타이머의 다음 시각(진행 중이거나 읽지 못하면 `null`). |
| `ServerUnit` | `name: string`, `up: boolean \| null`, `state: string`, `lastRunFailed: boolean`, `changedAt: number \| null` | 감시 서비스 하나. `name`은 설정의 이름표 또는 유닛·컨테이너·프로세스 이름, `up`은 읽지 못했으면(상태 보고 없음 포함) `null`, `state`는 systemd의 `active (running)`(없는 유닛은 `not-found`), 컨테이너의 `running (healthy)`·`exited`(없는 컨테이너는 `not-found`, `unhealthy`는 꺼짐) 또는 프로세스 검사의 `running`·`not running`. 타이머는 켜져 있으면 켜짐이고, 띄운 서비스가 `failed`면 `lastRunFailed`. `changedAt`은 `server_unit_changes`의 마지막 행 시각. |
| `ServerSample` | `at: number`, `cpu: number \| null`, `memory: number \| null`, `disk: number \| null`, `gpu: number \| null`, `gpuMemory: number \| null` | `GET /api/server-status/history`의 1분 한 칸(`server_samples` 한 행). |
| `ServerProcess` | `user: string`, `command: string`, `memoryBytes: number` | `GET /api/server-status/processes`의 한 줄. `/proc/<pid>/status`의 `Name`(15바이트까지)·실제 uid의 계정 이름(없으면 uid)·`VmRSS`만 읽는다. 명령줄 인자는 비밀값이 들어 있을 수 있어 읽지 않는다. |
| `VmStatus` | `enabled: boolean`, `level: 'ok' \| 'warn' \| 'problem'`, `reasons: StatusReason[]`, `thresholds: StatusThresholds`, `online: boolean`, `receivedAt`·`attemptedAt: number \| null`, `error: string \| null`, `uptimeSeconds: number \| null`, `cpu: { cores: number, percent: number \| null, load: [number, number, number] } \| null`, `memory: { total, used, percent, swapTotal, swapUsed } \| null`, `disk: { mount: '/', total, used, percent } \| null`, `container: { name: string, state: string, up: boolean, startedAt: number \| null } \| null` | `GET /api/server-status/vm`(상태 소유자만). 3절 `harness_host`와 하네스 받기의 시각·실패 코드로 그때 만든다. `enabled`가 `false`(하네스 받기 꺼짐)면 `thresholds` 말고는 비어 있다. `thresholds`는 서버와 같은 기준값(VM도 이것으로 판정한다). `online`은 마지막 수신이 15분 안. 판정은 `serverstatus.judgeVM`: 15분 넘게 못 받으면 `stale` 주의, 1시간 넘거나 받은 적 없으면 문제, 컨테이너가 꺼졌으면(`unit`, `running`이 아니거나 `unhealthy`) 문제, 컨테이너를 읽지 못했으면(`unit-unknown`) 주의, CPU·메모리·디스크는 `ServerStatus`와 같은 기준값. 서버의 `level`·알림에는 들어가지 않는다. 화면이 열려 있는 동안 1분마다 받고 캐시하지 않는다. 24시간 그래프는 `GET /api/server-status/vm/history`의 `ServerSample[]`(약 5분 간격, 디스크는 `/`)다. |
| `HackathonFilter` | `hiddenSources: HackathonSource[]`, `hiddenFields: ContestField[]`, `hiddenTargets: ContestTarget[]`, `online: boolean`, `places: string[]`, `freeOnly: boolean`, `showEvents: boolean` | 항목의 출처(`source`와 `others[].source`) 중 하나라도 `hiddenSources`에 없고, `fields` 중 하나라도 보이는 분야이고(`event`는 `showEvents`가 켜졌을 때, 나머지는 `hiddenFields`에 없을 때), `targets`가 비었거나 그중 하나라도 `hiddenTargets`에 없고, `freeOnly`면 `free`가 `false`가 아니며, (`online`이 켜져 있고 온라인 항목이거나, 온라인이 아니면서 나라를 아는 장소가 하나도 없거나, `places`에 맞는 장소가 있는) 항목만 보여 준다. `places`의 값은 나라 전체(`KR`, 지역 미상 장소 포함) 또는 `나라:지역`(`KR:서울`, `US:California`)이다. 숨긴 출처·분야·대상을 저장하므로 새로 추가된 출처·분야는 기본으로 보인다(`hiddenFields`·`hiddenTargets`가 없으면 `[]`, 알 수 없는 대상은 버린다). 예외로 `event`(이벤트·모집)는 `hiddenFields`에 넣지 않고 `showEvents`로 정하며, 없으면 `false`라 기본으로 숨는다. 예전 형식 `sources`는 빠진 쪽을 숨긴 출처로, 예전 `regions`(`서울` 같은 시/도 이름)는 `KR:<이름>`으로 옮기고 시/도가 아닌 이름은 버린다. |
| `HackathonSource` | `'devevent' \| 'devpost' \| 'devfolio' \| 'unstop' \| 'mlh' \| 'contestkorea' \| 'linkareer' \| 'thinkgood' \| 'allcon' \| 'wevity'` | Dev-Event(brave-people/Dev-Event README의 `대회` 항목), Devpost(온라인), Devfolio, Unstop, MLH, 콘테스트코리아(전 분야 공모전), 링커리어(대학생 공모전), 씽굿·올콘·위비티(전 분야 공모전). |
| `HackathonPeriodKind` | `'apply' \| 'event' \| 'submission'` | `start`~`end`가 접수·신청 기간(Dev-Event `접수`, 콘테스트코리아·링커리어·씽굿·올콘·위비티, 그 밖의 출처의 신청 마감), 행사 일시(Dev-Event `일시`, MLH), 제출 기간(Devpost)인지. |
| `ContestField` | `'hackathon' \| 'it' \| 'science' \| 'idea' \| 'design' \| 'etc' \| 'event'` | 공모전 분야. 해커톤·개발 대회, IT·SW·게임, 과학·공학·데이터·AI, 기획·아이디어·창업·마케팅, 디자인·영상·사진·미술·캐릭터, 그 밖의 모든 분야, 공모전이 아닌 공고(`이벤트·모집`: 댓글·구독·퀴즈 이벤트, 마라톤, 입주작가·참여기업·장학생·교육생 모집 등). `event`는 다른 분야와 함께 오지 않는다. 서버가 합친 뒤 제목에 그런 말이 있고 공모전·대회·해커톤·챌린지 같은 말이 없으면 `event`로 바꾼다(해커톤 출처 제외). |
| `ContestTarget` | `'teen' \| 'university' \| 'adult'` | 참가 대상. 청소년(초·중·고등학생 포함), 대학생(대학원생 포함), 일반인(직장인 포함). 화면에는 `청소년`·`대학생`·`일반인`, 셋 다면 `누구나`로 쓴다. |
| `HackathonAlias` | `id: string`, `source: HackathonSource`, `url: string` | 대표 항목에 합쳐진 같은 공모전(다른 출처, 또는 같은 출처의 중복 게시). `id`는 그 출처의 `Hackathon.id`, `url`은 https만. |
| `Hackathon` | `id: string`, `source: HackathonSource`, `title: string`, `url: string`, `host: string`, `online: boolean`, `places: HackathonPlace[]`, `free: boolean \| null`, `tags: string[]`, `prize: string`, `periodKind: HackathonPeriodKind`, `fields: ContestField[]`, `targets: ContestTarget[]`, `others: HackathonAlias[]`, `addedAt: number`, `previousEnd: string \| null`, `start: string \| null`, `end: string` | 모집 중이거나 곧 열리는 공모전(해커톤 포함) 한 건. 이름은 처음 해커톤만 다룰 때의 것이며 저장된 키와 맞추려고 유지한다. `id`는 `<출처>:<출처의 id 또는 url>`, `url`은 https만. `places`는 오프라인 장소(온라인 전용이거나 장소를 모르면 빈 배열), `free`는 출처가 밝히지 않으면 `null`, `prize`는 평문(없으면 `''`). `fields`는 비지 않으며 해커톤 전용 출처(Devpost·Devfolio·Unstop·MLH·Dev-Event)는 `['hackathon']`이다. `targets`는 `teen`·`university`·`adult` 순서로 중복 없이, 출처가 밝히지 않으면 `[]`, 누구나면 셋 다다. `others`는 이 항목에 합쳐진 같은 공모전(없으면 `[]`), `addedAt`은 서버가 이 공모전을 새로 알게 된 Unix 밀리초(처음 본 시각, 단 출처의 게시 시각이나 접수 시작이 그보다 7일 넘게 이르면 그 시각; 추적 시작 때 이미 있던 것은 `0`), `previousEnd`는 최근 14일 안에 `end`가 바뀌었으면 바뀌기 전 값, 아니면 `null`이다(`contest_seen`). 시각을 주지 않은 날짜는 `YYYY-MM-DD`, 시각이 있으면 `+09:00` RFC 3339이며 날짜만 있는 `end`는 그날 서울 24시까지다. 목록 자체는 서버가 조회해 주며 SQLite에 저장하지 않는다. |
| `HackathonPlace` | `country: string`, `region: string`, `label: string` | 오프라인 장소 하나. `country`는 ISO 3166-1 alpha-2(`KR`, `US`), 알 수 없으면 `''`. `region`은 한국이면 17개 시/도 짧은 이름(`서울`·`부산`·`대구`·`인천`·`광주`·`대전`·`울산`·`세종`·`경기`·`강원`·`충북`·`충남`·`전북`·`전남`·`경북`·`경남`·`제주`), 그 밖의 나라는 영어 주·도 이름(미국·캐나다 약자는 풀어 씀: `CA` → `California`), 모르면 `''`. `label`은 출처의 장소 원문(`서울 강남구`, `London, Ontario`)이다. |
| `HackathonList` | `items: Hackathon[]`, `failed: HackathonSource[]` | `end`가 이른 순, 끝난 항목 제외, 같은 공모전은 한 항목으로 합침(`others`). `failed`는 마지막 조회가 실패한 출처이며 그 출처는 서버에 남은 이전 목록(없으면 빈 목록)으로 채운다. |
| `ContestMark` | `id: string`, `status: 'interested' \| 'applied' \| 'hidden'`, `updatedAt: number`, `title: string`, `url: string`, `end: string \| null` | 3절 `contest_marks`의 API 모양. 관심·지원함·숨김 중 하나이며 숨김 표시가 있는 항목은 목록·위젯에서 빠지고 화면의 `숨김` 보기에만 보인다. 관심 항목은 위젯과 목록 맨 앞에 보인다(위젯은 `★`). 화면의 관심·지원함·숨김 보기는 필터를 무시하고(검색은 적용) 표시한 항목을 모두 보이며, 목록에서 빠진(끝났거나 출처에서 내려간) 관심·지원함 항목은 저장된 `title`·`url`·`end`로 그 보기 끝에 보인다. |
| `HarnessStatus` / `HarnessSnapshot` / `HarnessEntry` / `HarnessAttention` | `enabled: boolean`, `pulledAt`·`attemptedAt`·`failingSince: number \| null`, `error: string \| null`, `snapshot: { generatedAt: string, counts: Record<string, number>, entries: HarnessEntry[], attention: HarnessAttention[] } \| null`. `HarnessEntry`: `id`(`[a-z0-9-]+`)·`title`·`organizer`·`url`(`''` 또는 http(s))·`state: string`, `deadline`·`type`·`updatedAt: string \| null`, `level`·`priority: number \| null`, `questions`·`reasons: string[]`, `latestScore: { stage, verdict: string \| null, total, target: number \| null } \| null`, `since: number \| null`, 게이트 통과 공모전만 `tight?: boolean`(마감 빠듯), 소유자에게만 `approved?: boolean`(진행), 소유자에게만 `lastReply?: { runId: string, at: string, text: string, answeredRequestId?: string }`(배정됨·진행 중·계획 검토·제출 승인 대기·보류 공모전의 세션 마지막 답, `text`는 3500자까지 여러 줄). 제출 승인 대기 공모전만 `submitApproved?: boolean`(지금 요청에 대한 제출 승인이 기록됨), 소유자에게만 `finalFiles?: { name: string, sha256: string, size: number \| null, pages: number \| null }[]`(승인할 최종 PDF, 최대 20개. 받기는 `GET /api/contest-harness/finals/{id}/{sha256}`). 소유자에게만 `autoStart?: { enabled: boolean, stoppedCode: string \| null, stoppedAt: number \| null, launchedId: string \| null, launchedAt: number \| null }`. `HarnessAttention`: `id`, `code: string`, `next: string \| null` | `GET /api/contest-harness`(3절 `harness_export`·`harness_states`). 공모전 화면의 진행·확인 필요 탭이 열릴 때와 1분마다 받으며 캐시하지 않는다. 모든 글은 남의 페이지를 읽은 에이전트가 쓴 것이므로 텍스트로만 보이고 링크는 `http(s)`만 연다. `lastReply`는 접힌 칸에 일반 글로만 보인다. 마지막 받기가 실패했으면 마지막으로 받은 자료와 함께 실패 코드와 실패가 시작된 시각을 보인다 |
| `MailProvider` | `'gmail' \| 'microsoft' \| 'naver' \| 'imap'` | Gmail(메일 전용 Google 연결, 여러 개), Microsoft(Outlook.com·M365, 별도 OAuth 연결), 네이버(`imap.naver.com`), 기타 IMAP(호스트 직접 입력). |
| `MailAccount` | `id: string`, `provider: MailProvider`, `label: string`, `host: string`, `username: string` | 이 기기에 등록한 메일 계정. `id`는 브라우저 UUID. `label`은 사용자가 입력하지 않는 표시용 메일 주소(앞뒤 공백을 뺀 1~40자, 넘으면 자름): `gmail`은 그 Gmail 주소, `naver`·`imap`은 `username`에 `@`가 있으면 그대로, 없으면 `username@<host에서 앞의 imap.·mail.을 뺀 도메인>`(예 `someone@naver.com`)이며 저장값을 읽을 때마다 다시 계산한다. `microsoft`는 주소를 받지 않으므로 `Microsoft`. `host`는 IMAP만 쓰고(`naver`는 `imap.naver.com` 고정) 그 밖은 `''`. `username`은 IMAP 로그인 이름, `gmail`은 `GmailAccount.id`, `microsoft`는 `''`. |
| `GmailAccount` | `id: string`, `email: string` | 3절 `gmail_tokens`의 API 모양. `id`는 Google 계정 id(`sub`, `^[0-9]{1,64}$`), `email`은 그 Gmail 주소. |
| `MailMessage` | `id: string`, `from: string`, `fromAddress: string`, `subject: string`, `preview: string`, `date: string \| null`, `unread: boolean`, `url: string` | 받은편지함 메시지 한 건의 요약. 본문 전체는 보내지 않는다(연 메일은 `MailBody`). `from`은 보낸 사람 이름(없으면 주소), `fromAddress`는 보낸 사람 주소(모르면 `''`), 제목이 없으면 `''`, `preview`는 본문 앞부분의 평문 한 줄(공백·줄바꿈을 한 칸으로, HTML 제거, 200자 이하, 없거나 받을 수 없으면 `''`), `date`는 RFC 3339(해석 불가 시 `null`), `url`은 웹메일에서 그 메시지를 여는 https 주소(IMAP은 `''`). 제목·이름의 MIME encoded-word는 서버가 풀어서 준다. 예전 캐시에 `fromAddress`·`preview`가 없으면 `''`로 읽는다. |
| `MailBox` | `unread: number \| null`, `messages: MailMessage[]` | 받은편지함의 안 읽은 수(모르면 `null`)와 새것부터 최대 20개. 위젯은 고른 계정(기본 모든 계정 합침)을 `date` 내림차순으로, 위젯 높이에 온전히 들어가는 줄 수만큼 보이고, `#/mail` 화면은 계정별로 모두 보인다. |
| `MailBody` | `contentType: 'text' \| 'html'`, `content: string`, `images: MailImage[]` | 메일 화면에서 연 메시지 한 건의 본문 전체. 첫 `text/html` 부분(없으면 첫 `text/plain` 부분)을 전송 인코딩·문자셋을 풀어 UTF-8로 준다. 첨부(`attachment`·파일 이름 있는 부분)는 받지 않고, 본문 부분이 없으면 `text`·`''`다. 4MiB를 넘으면 글자 경계에서 자른다. `images`는 HTML이 `cid:`로 가리키는 인라인 이미지만(최대 30개·합계 8MiB, `text`는 `[]`). 브라우저는 메일 화면이 열려 있는 동안 메모리에만 최근 30개를 두고 저장소에 쓰지 않는다. `html`은 신뢰하지 않는 마크업이라 스크립트·양식·상위 이동이 없는 `sandbox` 틀에, 이미지는 `data:`와 `GET /api/mail/image`만 허용하고 나머지 네트워크는 막는 CSP와 함께 표시한다. 기본은 메일의 배경을 지우고 어두운 글자를 밝게 바꿔 대시보드 바탕에 보이고, '원래 배경으로 보기'로 보낸 그대로(흰 바탕) 볼 수 있다. |
| `MailImage` | `contentId: string`, `contentType: 'image/png' \| 'image/jpeg' \| 'image/gif' \| 'image/webp' \| 'image/avif' \| 'image/bmp'`, `data: string` | `MailBody`의 인라인 이미지 하나. `contentId`는 꺾쇠를 뺀 Content-ID(대소문자 무시로 `cid:`와 맞춤), `data`는 표준 base64. SVG는 보내지 않는다. |
| `ImapMailRequest` | `host: string`, `username: string`, `password: string` | `POST /api/mail/imap`·`POST /api/mail/imap/messages/{uid}` 본문. 포트는 993 고정. |

시계·검색·우주 배경에는 영속 엔티티가 필요 없다.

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
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | 서버 환경변수로 주입(운영자가 서버의 `server.env`에 설정) | 저장소의 실제 값, SQLite, 브라우저 저장소, API 응답·로그 |
| `DASHBOARD_TOKEN_KEY` | 서버 환경변수. base64로 인코딩한 32바이트 AES-256-GCM 키 | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| 예전 주식 기능 때 계정이 저장한 증권사 키 | SQLite `stock_broker_links.credentials`의 암호문(서버가 읽지 않음, 백업에도 들어감). 암호화 키 `DASHBOARD_BROKER_KEY`는 더 쓰지 않으며 표를 지운 뒤 `server.env`에서 뺀다('주식 표 정리') | 평문 파일·DB, 브라우저 저장소, API 응답·로그 |
| Google refresh token | SQLite `google_tokens.refresh_token`의 계정별 암호문만 영속 저장 | 평문 파일·DB, 브라우저, API 응답·로그 |
| Google access token | 계정별 서버 메모리에서만 사용 | 파일·DB·브라우저·로그 |
| eclass·FOR-S 세션 | Firefox가 관리하는 로그인 세션을 요청에 사용. 앱이 쿠키 값을 추출·직접 보관하지 않음 | 서버 전송, 프로젝트 파일, 앱 캐시·DB·로그 |
| 학교 비밀번호·복구키 | 프로젝트가 입력·보관하지 않음. Vaultwarden/Bitwarden을 사용 | 프로젝트의 모든 저장소 |
| 메일 앱 비밀번호(네이버·IMAP) | 브라우저 IndexedDB `dashboard-mail`의 암호문(꺼낼 수 없는 키). 조회 요청 본문으로만 서버에 보내며 서버는 처리 중 메모리에만 둔다 | SQLite, 서버 파일, `localStorage`, 배치 `config`, API 응답·로그 |
| `MICROSOFT_CLIENT_SECRET` | 서버 환경변수(`server.env`) | 저장소의 실제 값, SQLite, 브라우저, API 응답·로그 |
| Microsoft refresh token | SQLite `microsoft_tokens.refresh_token`의 암호문 | 평문 파일·DB, 브라우저, API 응답·로그 |
| Microsoft access token | 계정별 서버 메모리 | 파일·DB·브라우저·로그 |

**설계 선택:** 앱에는 로그인이 없고 계정은 tailnet 로그인이다. Google 캘린더는 state·PKCE를 사용하는 동의(`/api/calendar/connect`·`/api/calendar/callback`)로 연결하며 범위는 `https://www.googleapis.com/auth/calendar.events`(일정 읽기·쓰기)뿐이다. Gmail은 캘린더와 별개의 메일 전용 동의(`/api/mail/gmail/connect`)로 연결하므로 캘린더와 다른 Google 계정의 Gmail도 붙일 수 있다. refresh token 만료·폐기, 암호화 키 교체, 또는 읽기 전용 시절의 동의로 캘린더를 읽거나 쓰지 못하면 위젯의 'Google 캘린더 연결'에서 다시 동의한다. OAuth 앱이 테스트 상태이면 refresh token이 7일 뒤 만료될 수 있다. 쿠키 원문·OAuth 코드·토큰·상위 응답 본문은 로그에 남기지 않는다.

`DASHBOARD_DB`(DB 경로)와 `DASHBOARD_WEB_DIR`(정적 파일 경로)은 비밀값이 아니다. 실제 비밀값이 든 `.env`나 발급 스크립트를 저장소에 만들지 않는다.

## 7. 남은 확인 사항

- FOR-S 시간표의 학기 코드·교시·세션 사용 가능성, eclass의 위 후보 필드·조회 부작용은 로그인 후 확인 전까지 미확인이다.
- 앱 인증은 tailnet 신원이며(허용 목록 `DASHBOARD_TAILNET_LOGINS`) tailnet ACL의 허용 기기 범위는 별도로 확인한다. 개인 메모·일정·시간표의 로컬 캐시와 SQLite는 별도 암호화를 제공하는 보관함이 아니므로 OS·브라우저 프로필 접근 통제에 의존한다.
- 배포 전 Google 웹 클라이언트의 redirect URI·캘린더 일정 범위(`calendar.events`)·테스트 사용자를 설정한다. 최초 마이그레이션 전에 DB를 백업한다.
