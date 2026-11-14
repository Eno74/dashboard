# dashboard

Firefox 새 탭 확장과 ser8 Go 서버로 만드는 개인 대시보드. 요구사항, 데이터, 기술 스택, 로드맵은 `README.md`를 기준으로 하고, 작업에 필요한 섹션만 읽는다.

## 구조
- `cmd/server/`: `package main` 하나로 된 HTTP 서버 (ser8, Linux, systemd). 외부 의존성 없음.
  - `main.go`: 라우트 등록 (Go 1.22+ 패턴 `"PATCH /api/todos/{id}"`), `100.88.225.5:8090`(ser8 Tailscale IP)에서 대기
  - `todo.go`: 할 일 CRUD. 메모리 슬라이스 + `mu sync.Mutex` (로드맵 2-5에서 SQLite로 교체)
  - `chat.go`: `POST /api/chat` → Deploy의 DeepSeek 프록시. 환경변수 `DEPLOY_API_KEY`(필수), `DEPLOY_BASE_URL`(선택)
- 확장(WXT + React + TypeScript)은 아직 없다. 만들 때 README 기술 스택을 따른다.

## 코드 규칙
- 표준 `net/http`만 쓴다. 핸들러는 최상위 함수로 두고 경로 값은 `r.PathValue`로 읽는다.
- 오류는 `http.Error`로 보낸다: 입력 오류 400, 없음 404, 상위 API 실패 502. 상위 응답 본문은 로그에만 남긴다.
- JSON 응답은 `Content-Type: application/json`을 설정한 뒤 `json.NewEncoder(w).Encode`로 쓴다.
- 식별자와 코드 주석은 영어, README와 문서는 한국어.
- 커밋 메시지는 Conventional Commits 형식의 영어로 쓴다 (`feat: add deleteTodo`, `fix: ...`, `docs: ...`).

## 검증
- 컴파일 확인은 `go build` 대신 `go vet ./...`로 한다 (산출물 없음).
- 핸들러 테스트는 `cmd/server/*_test.go`에서 `httptest.NewRecorder()`로 핸들러를 직접 호출하고, 경로 값은 `req.SetPathValue`로 넣는다. 상위 API는 `httptest.NewServer`를 띄우고 `DEPLOY_BASE_URL`로 연결한다.

## 병렬 작업 (Orca)
- 새 worktree는 base ref `origin/main`에서 시작한다. 넘길 작업에 필요한 변경은 먼저 커밋·푸시한다.
- 독립 작업 하나에 worktree 하나:
  `orca worktree create --name <slug> --no-parent --agent omp --prompt "<지시>" --json`
- 지시에는 목표, 수정할 파일, 완료 기준(실행할 테스트·명령)을 적는다. worker가 탐색에 쓰는 토큰이 줄어든다.
- 같은 파일을 고치는 작업은 동시에 돌리지 않는다. `main.go` 라우트 등록은 공통 충돌 지점이므로 각 작업은 라우트 줄 추가만 한다.
- 확장(`package.json`)을 추가할 때 루트 `orca.yaml`의 `scripts.setup`에 의존성 설치를 넣는다. 새 worktree는 깨끗한 체크아웃이라 `node_modules`가 없다.
