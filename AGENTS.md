# dashboard

일반 홈페이지와 ser8 Go 서버로 만드는 개인 대시보드. 요구사항, 데이터, 기술 스택, 로드맵은 `docs/features.md`를 기준으로 하고, 작업에 필요한 섹션만 읽는다. 설계는 `docs/data-model.md`와 `docs/architecture.md`에 있다.

## 구조
- `cmd/server/`: 조립을 맡는 `package main` HTTP 서버 (ser8, Linux, systemd). 리소스 1개 = 파일 1개.
  - `main.go`: 설정·DB 열기·라우트 등록 (Go 1.22+ 패턴 `"PATCH /api/todos/{id}"`)·수집기 시작, `100.88.225.5:8090`(ser8 Tailscale IP)에서 대기
  - `listen.go`·`peer_linux.go`(`tailscale serve`의 연결만 받는다), `static.go`, `origin.go`, `backup.go`와 아직 패키지로 옮기지 않은 리소스(`todo.go` 등).
- `internal/`: 기능별 Go 패키지. 의존 방향은 `cmd/server` → `internal/<기능>` → `store`·`shared`이고, 기능 패키지끼리는 import하지 않는다. 기능 패키지는 `Register(mux, authed)`로 자기 라우트를 등록한다(`docs/architecture.md` '서버 경계').
  - `store/`: SQLite(`modernc.org/sqlite`) 열기와 embed해 적용하는 스키마 `schema.sql`.
  - `shared/`: 공용 도우미(`WriteJSON`, `InternalError`, `EnvOr`, `Seoul`, `DateLayout`, `NowMillis`). `ratelimit/`: 클라이언트별 요청 제한. `testutil/`: 기능 패키지 테스트의 요청 도우미(테스트만 import).
  - `oauth/`: 캘린더·메일이 같이 쓰는 Google OAuth 클라이언트, refresh token 봉인(AES-256-GCM), PKCE state 쿠키, access token 캐시. 비밀값·토큰 키는 이 패키지 밖으로 내보내지 않는다.
  - `auth/`(tailnet 로그인으로 계정 정하기: 허용 목록 `Gate`, 계정 확인 `Authed`, `/api/auth/me`), `calendar/`(Google Calendar), `mail/`(Gmail·Microsoft·IMAP·메일 이미지). `calendar`와 `mail`은 `oauth`만 같이 쓰고 서로 import하지 않는다.
  - `theme/`(계정 색 테마 `/api/theme`: 형식 확인과 저장만. 색 계산과 대비 확인은 웹 `src/theme/theme.ts`).
  - `customapi/`(사용자 API 위젯의 출처 `/api/custom-apis*`: 서버가 대신 가져오는 JSON 주소와 봉인한 요청 헤더, 출처별 응답 캐시와 계정별 가져오기 제한. 헤더 값은 브라우저로 내보내지 않는다).
  - `githubrepos/`(GitHub 위젯의 공개 저장소 요약 `/api/github/repos`, 선택 `GITHUB_TOKEN`), `stockslink/`(별도 주식 서비스로 가는 링크 `/api/stocks-link`와 소유자용 요약 `/api/stocks-summary`. 주식 기능 자체는 Eno74/stocks가 맡는다), `economy/`(ECOS), `hackathons/`(공모전 목록·표시, VM의 공모전 하네스를 ssh로 받는 `/api/contest-harness`와 그 알림·공모전 봇 패널의 보기), `serverstatus/`(서버 컴퓨터 상태 `/api/server-status*`, 1분 수집·판정 `Judge`·서비스 감시·알림 판단, 상태 소유자만), `discord/`(디스코드 봇 둘: 서버 상태 봇 `LoadStatus`와 공모전 봇 `LoadContest`는 따로 만든 애플리케이션. 각자 채널 알림 `Post`, 자기 guild 명령 등록, 명령·버튼을 받는 gateway 연결 `StartGateway`, 공모전 봇이 채널에 두고 고쳐 쓰는 패널 `KeepPanel`과 그 버튼. `main.go`의 `startDiscord`가 `serverstatus`·`hackathons`와 함수로 잇는다).
- `web/`: Vite + React + TypeScript 홈페이지 (npm, Node 22.12 이상).
  - `src/start/`: 시작화면, `src/dashboard/`: 대시보드, `src/widgets/`: 위젯과 공통 카드(`Card.tsx`), `src/layout/`: 설정대로 카드를 놓는 `PageLayout`, 위젯에서 들어가는 화면의 틀 `DivePage`, `src/space/`: 하늘 그림(`spaceSky.ts`와 워커, `useSpaceSky.ts`)과 화면 전환(`portalTransition.ts`, `skyWarp.ts`), `src/styles/shared.css`: 시작화면과 대시보드가 같이 쓰는 하늘·검색·전환 연출.
  - `src/palette/`: 모든 화면 위의 빠른 검색(`/`·Ctrl+K)과 단축키 도움말(`?`). `lib/jump.ts`로 할 일·메모 위젯에 항목 보여 주기를 요청한다.
  - 기능 폴더(`stockslink`, `mail`, `hackathons`, `serverstatus`, `github`, `customapi`, `theme`)는 화면과 함께 그 기능의 서버 요청(`api.ts`), 데이터 모델 타입(`model.ts`), 계산·도우미와 테스트를 둔다(예: `mail/mailAccounts.ts`). 다른 화면 폴더(`start`, `dashboard`, `widgets`)도 그 화면만 쓰는 도우미를 옆에 둔다(예: `start/search.ts`, `widgets/eclassCourses.ts`). `src/lib/`에는 여러 화면이 같이 쓰는 것만 둔다: 요청 도우미와 대시보드 공용 리소스(`api.ts`·`model.ts`: 계정, 링크, 메모, 할 일, 시간표, 캘린더, 식단, 업비트·ECOS), 시세 표시 도우미(`markets.ts`), 캐시·설정, 세션, 경로, 배치, 공용 훅.
  - `src/lib/layoutConfig.ts`: 화면마다 어떤 카드가 어디에 어떤 크기로 놓이는지 정하는 단일 설정. 배치만 바꿀 때는 이 파일만 고친다(`docs/features.md` '배치와 위젯 자리').
  - CSS 소유권: `src/style.css` 전역 기본, `styles/layout.css` 간격 단계·카드 토큰·페이지 틀·페이지 격자·카드 뼈대(`.page`, `.page-bar`, `.layout-*`, `.card*`)와 모든 팝업·대화상자가 쓰는 팝업 뼈대(`.popup*`, `.modal`, `.icon-button`, 컴포넌트는 `widgets/Popup.tsx`의 `Modal`·`PopupHead`·`useConfirm`), 팝업과 카드 본문의 입력 칸(`.popup`·`.card-body` 안의 입력·textarea·select와 그 밖의 `.field`, 높이 `--control-height`), `start/start.css` 시작화면, `dashboard/dashboard.css` 대시보드 막대·격자 항목·공통 알약(`.pill`, `.pill-primary`, `.pill-quiet`, `.pill-danger`), `widgets/widgets.css` 위젯 내부, `palette/palette.css` 빠른 검색·단축키 도움말, `theme/theme.css` 테마 화면. 색은 `styles/layout.css` `:root`의 색 토큰(`--text`·`--ink` 등, 계정 테마가 `theme/theme.ts`로 덮어씀)으로 쓰고, 토큰에 없는 색은 `light-dark(밝은 색, 어두운 색)`로 쓴다. 같은 선택자를 두 파일에서 덮어쓰지 않는다.
  - `src/lib/model.ts`: 공용 데이터 모델 타입(기능의 타입은 그 폴더의 `model.ts`), `src/lib/cache.ts`: 브라우저 캐시와 설정, `src/lib/usePointerDrag.ts`: 끌기 포인터 수명주기(재정렬·크기 조절 로직은 각 위젯에 둔다).
  - `demo/`: `npm run demo`가 Go 서버 대신 `/api`에 답하는 개발 전용 예시 데이터(지어낸 값만 넣는다). 빌드에는 들어가지 않는다.
  - `public/sw.js`: 오프라인 정적 앱 캐시. 서버 API는 캐시하지 않는다.
- `deploy/`: 대시보드가 아닌 ser8 계정에 설치하는 것. `status-report/`는 다른 계정의 사용자 유닛·rootless Podman 컨테이너를 서버 상태에 알려 주는 그 계정의 사용자 서비스와 설치 스크립트(`docs/architecture.md` '서버 상태').
- `.env.example`: 서버 환경변수 목록. 실제 값은 ser8에만 둔다.

## 코드 규칙
- 표준 `net/http`만 쓴다. 경로 값은 `r.PathValue`로 읽는다. DB를 쓰는 핸들러는 그 패키지의 서버 구조체(`cmd/server`의 `*server`, `hackathons.Server` 등)의 메서드로 만든다.
- 오류는 `http.Error`로 보낸다: 입력 오류 400, 없음 404, 상위 API 실패 502. 상위 응답 본문이나 비밀값·개인정보는 로그에 남기지 않는다.
- JSON 응답은 `Content-Type: application/json`을 설정한 뒤 `json.NewEncoder(w).Encode`로 쓴다.
- 데이터 모델을 바꾸면 `docs/data-model.md`, `internal/store/schema.sql`, 웹의 해당 `model.ts`(`web/src/lib/model.ts` 또는 `web/src/<기능>/model.ts`)를 같이 고친다.
- 웹의 import 방향은 화면 → `widgets` → 기능 모듈 → `space`·`lib`, 조정자 → `sources` → 기능 모듈·`lib`다. 기능 모듈은 기능 폴더의 `api.ts`, `model.ts`와 다른 화면이 쓰는 계산 모듈(`hackathons/hackathons.ts`·`useNow.ts`, `mail/mailAccounts.ts`, `serverstatus/serverStatus.ts`)이고, `lib`과 같은 폴더의 다른 기능 모듈만 import한다. 기능 폴더의 그 밖의 파일(화면 컴포넌트, 화면 전용 계산, CSS)은 그 폴더 밖에서 `App.tsx`, `main.tsx`만 import한다. `space`는 `lib`만 import한다. `lib`은 기능 폴더를 import하지 않는다. 예외는 캐시 등록 지점 `lib/cache.ts`(캐시 형식 검사와 타입)와 `lib/model.ts`의 `Settings`(`HackathonFilter`)다. `widgets`는 `sources`를, `sources/<연동>`은 다른 연동을 import하지 않는다.
- 식별자와 코드 주석은 영어, 문서는 한국어. README는 한국어(`README.md`)·영어(`README.en.md`)·중국어 간체(`README.zh.md`)·일본어(`README.ja.md`)를 두고, 하나를 고치면 넷의 사실을 같이 맞춘다.
- 커밋 메시지는 Conventional Commits 형식의 영어로 쓴다 (`feat: add deleteTodo`, `fix: ...`, `docs: ...`).
- "출시"(예: "출시해줘")는 커밋·푸시·배포를 한 번에 요청한 것이다. 순서: ① 바뀐 범위의 검증 전부(Go: `gofmt -l .`·`go vet ./...`·`go test ./...`, 웹: '검증'의 네 명령), 하나라도 실패하면 멈추고 보고 ② 보안 검토 대상 파일('작업 분담' 표)이 바뀌었으면 `security-reviewer` ③ 이 작업의 변경만 커밋하고 남은 미커밋 변경은 보고에 적는다 ④ 푸시 ⑤ `deploy` skill로 배포, `systemctl is-active`와 바뀐 API 응답 확인. 그 밖에는 커밋·푸시·배포를 따로 요청받을 때만 한다.

## 검증
- 컴파일 확인은 `go build` 대신 `go vet ./...`로 한다 (산출물 없음).
- 핸들러 테스트는 코드 옆 `*_test.go`(`cmd/server/`, `internal/<기능>/`)에서 `httptest.NewRecorder()`로 핸들러를 직접 호출하고, 경로 값은 `req.SetPathValue`로 넣는다. 기능 패키지는 `testutil.Authed`로 등록한 라우트에 `testutil.AsUser`로 요청한다. 상위 API는 `httptest.NewServer`를 띄우고 각 연동의 base-URL 환경변수 재정의(예: `GOOGLE_TOKEN_URL`, `DORM_MEAL_BASE_URL`)로 연결한다.
- 웹: `npm --prefix web run compile`, `npm --prefix web test`, `npm --prefix web run lint`, `npm --prefix web run build` (결과물 `web/dist/`). 테스트는 코드 옆 `*.test.ts`에 둔다.
- 의존성(`go.mod`, `web/package-lock.json`)을 바꾸면 `node scripts/third-party-notices.mjs`로 루트 `THIRD_PARTY_NOTICES.txt`를 다시 만든다. CI가 `--check`로 확인한다. `web/dist/THIRD_PARTY_NOTICES.txt`는 빌드 때 `web/notices.mjs` 플러그인이 만든다.

## 작업 분담 (서브에이전트)
부모 에이전트가 계획·분할·통합·최종 검증을 맡는다. 작은 작업은 나누지 않고 `task` 하나에 맡긴다. 서브에이전트는 대화 내용을 모르므로 지시에 목표, 수정할 파일, 확정된 계약(타입·API 경로·응답), 완료 조건을 적는다.

| 작업 | 에이전트 | 범위 |
|---|---|---|
| 고칠 위치를 모르는 조사 | `scout` | 읽기 전용. 관련 파일·심볼·제약을 보고 |
| 데이터 모델·API 계약 | 부모 또는 `task` 1개 (구현 전) | `docs/data-model.md`, `docs/architecture.md` API 표, `internal/store/schema.sql`, `web/src/lib/model.ts`와 기능 폴더의 `model.ts` |
| 서버 리소스 | `task` | `cmd/server/<resource>.go`와 테스트, `main.go` 라우트 줄. 기능 패키지가 있으면 `internal/<기능>/<resource>.go`와 테스트, 그 패키지 `Register`의 라우트 줄 |
| 서버 공통 (DB 초기화, 정적 제공, origin 검사) | `task` 1개 | `cmd/server/main.go`, `static.go`, `origin.go`, `internal/store/`, `internal/shared/`와 테스트 |
| 웹 연동 | `task` (연동마다 하나) | `web/src/sources/<연동>/` |
| 위젯 | `task` | `web/src/widgets/<Name>Widget.tsx`와 전용 컴포넌트, `registry.ts` 등록 줄, `lib/layoutConfig.ts` 자리 줄 |
| 시작화면·대시보드 배치 | `task` (화면마다 하나) | `web/src/start/`, `web/src/dashboard/` |
| 갱신 조정·오프라인 캐시 | `task` | `web/src/bootstrap.ts`, `web/src/registerServiceWorker.ts`, `web/public/sw.js` |
| 내용이 정해진 기계적 수정 (이름 변경, 문서 동기화) | `sonic` | 지시한 파일 |
| 여러 작업을 통합한 뒤 검토 | `reviewer` | 바뀐 파일 |
| 보안 검토 | `security-reviewer` | 비밀값·환경변수, `internal/oauth`·`internal/auth`·`cmd/server/listen.go`·`peer_linux.go`(tailnet 신원·`tailscale serve` 연결 확인·캘린더 OAuth·토큰 봉인), 메일 연결(`internal/mail`의 OAuth 콜백·IMAP·이미지 프록시), 디스코드 봇(`internal/discord`의 봇 토큰·gateway interaction·소유자 확인), `origin.go`, `static.go`, `web/public/sw.js`, 학교 세션, 바인드 주소를 바꾼 경우 |

- 파일이 겹치는 작업은 동시에 돌리지 않는다. 등록 지점(`cmd/server/main.go` 라우트, 기능 패키지의 `Register`, `web/src/widgets/registry.ts`, `web/src/lib/layoutConfig.ts`, `web/src/lib/api.ts`·`cache.ts`와 기능 폴더의 `api.ts`, `web/src/sources/server/index.ts`, `web/src/bootstrap.ts`)에 각자 줄을 추가하는 것만 예외다. 그 밖의 범위 밖 파일이나 등록 지점의 기존 줄을 바꿔야 하면 멈추고 부모에게 보고한다.
- 데이터 모델·API 계약 범위의 파일은 계약 작업만 고친다. 구현 중 계약이 바뀌어야 하면 멈추고 보고한다.
- 기존 테스트 위치: `cmd/server/`의 `server_test.go`(할 일·링크, 공용 헬퍼, 주식 서비스 경로), `accounts_test.go`(계정 격리·세션 필요 라우트·패키지 간 연결), `resources_test.go`(메모·시간표), `static_test.go`(정적 제공·origin), `meals_test.go`, 기능 패키지는 각 파일 옆(`internal/stockslink/stockslink_test.go`, `internal/mail/mail_test.go`의 `newTestServer`). 새 리소스 테스트는 그 리소스 파일 옆 `<resource>_test.go`에 둔다.
- 의존성 추가(`go.mod`, `web/package.json`)나 `docs/features.md` 범위 밖 기능이 필요하면 서브에이전트는 멈추고 보고한다. 사용자에게 묻는 것은 부모다.
- 서브에이전트는 검증 명령을 실행하지 않는다. 같은 worktree에서 `go vet`·`go test`와 `tsc`는 다른 에이전트가 작성 중인 파일까지 컴파일한다. 부모가 통합 후 한 번 실행한다: Go(`cmd/server/`, `internal/`)를 바꿨으면 `gofmt -l .`(빈 출력), `go vet ./...`, `go test ./...`, `web`을 바꿨으면 '검증'의 웹 명령 네 개.
- 지시와 결과 보고에 비밀값, 실제 계정 응답, 쿠키를 넣지 않는다.

## Skill (`.omp/skills/`)
skill을 쓰는 작업은 아래 에이전트가 맡는다. skill 안의 절차가 '작업 분담' 규칙보다 앞서지 않는다.

|skill|에이전트|비고|
|---|---|---|
|`web-verify`|부모|서브에이전트는 실행하지 않는다('작업 분담'). Orca worker는 자기 worktree에서 직접 실행한다.|
|`deploy`|부모|사용자가 요청할 때만. 서브에이전트·Orca worker에 넘기지 않는다. 보안 검토 대상 파일이 바뀌었으면 배포 전에 `security-reviewer`를 돌린다.|
|`firefox-profile`|부모 또는 `task` 1개|분석만 하고 코드는 고치지 않는다. 수정은 결과를 받아 부모가 '작업 분담'대로 나눈다. 기록 파일 경로만 넘기고 내용·URL은 지시에 넣지 않는다.|
|`add-widget`|위젯 `task` (리소스가 새로 필요하면 계약 작업 → 서버 리소스 `task` → 위젯 `task` 순)|부모는 지시에 이 skill 이름과 계약(타입·API·캐시 키)을 넣는다. 등록 지점(`registry.ts`, `dashboard/dashboard.css` 강조색 한 줄)은 줄 추가만.|
|`pointer-drag`|해당 위젯·화면 `task`|끌기 상호작용을 넣거나 고치는 작업에 함께 지정한다.|
|`portal-animation`|부모 또는 `task` 1개 (`portalTransition.ts`·`styles/shared.css` 전환 부분 단독 소유)|다른 화면 작업과 동시에 돌리지 않는다. 확인은 부모가 브라우저로 중간 정지 화면을 본다.|

## 병렬 작업 (Orca)
- 기본은 같은 세션의 서브에이전트다. 다른 에이전트가 필요하거나 별도 브랜치에서 따로 끝낼 작업만 Orca worker로 넘긴다.
- 새 worktree는 base ref `origin/main`에서 시작한다. 넘길 작업에 필요한 변경은 먼저 커밋·푸시한다.
- 독립 작업 하나에 worktree 하나:
  `orca worktree create --name <slug> --no-parent --agent omp --prompt "<지시>" --json`
- 작업 범위·등록 지점 규칙은 '작업 분담'과 같다. worker는 별도 worktree에서 돌므로 지시의 완료 조건에 검증 명령을 넣어 직접 실행하게 한다.
- `orca.yaml`의 setup이 새 worktree에서 `npm --prefix web ci`를 실행한다. 웹 작업 전에 `web/node_modules`가 없으면 같은 명령을 먼저 실행한다.
