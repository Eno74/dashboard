# 공모전 러너 API 계약

공모전 러너(별도 저장소 `Eno74/harness`, ser8의 별도 OS 사용자로 도는 LLM 에이전트)가 부르는 대시보드 API다. 러너는 소유자가 요청한 공모전의 공고를 읽고 요약(brief)과 초안을 만들어 이 API로 저장하고, 자기 상태(어떤 AI를 쓰는지, 실행 중인지)를 보고한다. 대시보드는 저장된 brief와 상태를 공모전 화면에 보여 줄 뿐 어디에도 제출하지 않는다.

러너가 쓰는 엔드포인트는 아래 세 개뿐이다. 러너 토큰은 이 세 경로에서만 통하고, 이 세 경로는 로그인 세션을 받지 않는다.

## 접속

- 주소: ser8 안에서는 `http://100.88.225.5:8090`(서버 바인드 주소), 밖에서는 `https://dash.eno74.party`. 경로는 같다.
- 쓰기 요청(`PUT`)에는 `Origin` 헤더와 세션 쿠키를 붙이지 않는다. `Origin`이 있으면 `https://<Host>`와 정확히 같아야 하며 아니면 403이다(브라우저 CSRF 방어).
- 요청·응답 본문은 UTF-8 JSON이다. 요청에 `Content-Type: application/json`을 붙인다. 응답에는 `Cache-Control: no-store`가 붙는다.

## 인증

```
Authorization: Bearer <DASHBOARD_RUNNER_TOKEN>
```

- 토큰은 ser8 `server.env`의 `DASHBOARD_RUNNER_TOKEN`이다. 생성: `openssl rand -base64 32`. 서버는 시작할 때 한 번 읽는다.
- 토큰이 비었거나 32자보다 짧으면 러너 API는 꺼진다. 이때 세 엔드포인트는 인증과 관계없이 **404**다(열리지 않는다).
- `Authorization` 헤더가 없거나 `Bearer <토큰>` 모양이 아니거나 값이 다르면 **401** `runner token required`와 `WWW-Authenticate: Bearer`다. 비교는 상수 시간이다.
- 로그인 세션 쿠키는 이 경로들에서 무시된다(토큰 없이 세션만 있으면 401). 러너 토큰은 다른 어떤 경로에서도 인증으로 받지 않는다(그 경로들은 세션 쿠키만 본다).
- 토큰과 요청 본문은 로그에 남기지 않는다.

## 공통 형식

- 글자 수는 유니코드 코드 포인트 기준이다.
- 시각은 Unix ms 정수다. 러너가 보내는 시각은 0보다 크고 서버 시각 + 5분 이하여야 한다.
- 공모전 id는 `<출처>:<출처의 id 또는 주소>`(`^[a-z]{2,20}:.+$`, 600바이트 이하)다. `devevent:https://…`처럼 `/`가 들어갈 수 있어 경로가 아니라 본문으로 보낸다.
- 백엔드 이름(`backend`)은 `^[a-z0-9][a-z0-9._-]{0,49}$`다. 소유자의 Claude 구독으로 도는 Claude Code CLI는 `claude-code`, 대체 백엔드 DeepSeek은 `deepseek`으로 보낸다.
- 모든 필드가 필수이며, `null`은 표에 `null`이라고 적은 필드만 받는다. 빈 값이 허용되는 문자열·배열은 `""`·`[]`로 보낸다. 모르는 필드, JSON 뒤에 남는 데이터는 400이다.
- 서버는 받은 문자열을 고치지 않고 저장한다. 대시보드는 모든 문자열을 믿지 않는 텍스트로 다룬다: HTML로 넣지 않고, Markdown 필드는 제목·목록·문단·코드·굵게·`http(s)` 링크만 해석해 텍스트로 그리며, 주소는 `http(s)`일 때만 링크로 만든다.

## GET /api/runner/contests?status=pending

brief를 기다리는 공모전 목록. "기다림"은 소유자가 공모전 화면에서 brief를 요청했고 그 뒤로 저장된 brief가 없다는 뜻이다. 자동 요청은 없다.

쿼리 `status`는 필수이며 지금은 `pending`만 받는다. 없거나 다른 값이면 400 `status must be pending`.

200 응답: 요청이 오래된 순, 최대 50개.

```json
[
  {
    "id": "devpost:21345",
    "title": "Example Hackathon 2026",
    "url": "https://devpost.com/hackathons/example",
    "end": "2026-12-01",
    "requestedAt": 1764000000000
  }
]
```

| 필드 | 형식 |
|---|---|
| `id` | 공모전 id |
| `title` | 요청할 때 화면에 보이던 제목 |
| `url` | 요청할 때의 공고 주소. 항상 `https://` |
| `end` | 목록의 마감. `YYYY-MM-DD`(서울 24:00까지) 또는 RFC 3339(`+09:00`). 모르면 `null` |
| `requestedAt` | 요청 시각 |

기다리는 것이 없으면 `[]`.

## PUT /api/runner/briefs

공모전 하나의 brief를 저장한다. 성공하면 **204**(본문 없음)이고 그 공모전은 기다림 목록에서 빠진다. 본문은 256KiB 이하.

```json
{
  "id": "devpost:21345",
  "summaryMd": "## 개요\n- 주제: ...",
  "eligibility": "대학생·일반인, 4인 이하 팀",
  "deadline": "2026-12-01 23:59 KST",
  "requirements": ["기획서 PDF 10쪽 이내", "시연 영상 3분"],
  "judging": "창의성 40, 완성도 30, 사업성 30",
  "draftMd": "# 초안\n...",
  "sourceUrls": ["https://devpost.com/hackathons/example", "https://example.org/rules"],
  "backend": "claude-code",
  "model": "claude-sonnet-4-5",
  "generatedAt": 1764000300000
}
```

| 필드 | 형식·제한 |
|---|---|
| `id` | 기다림 목록의 `id`. 소유자가 요청한 적 없는 id는 404 `unknown contest` |
| `summaryMd` | 요약 Markdown. 1~20000자 |
| `eligibility` | 참가 자격, 평문. 0~4000자 |
| `deadline` | 공고에서 읽은 마감, 평문 그대로(형식 검사 없음). 0~200자 |
| `requirements` | 제출물·요건 목록. 0~50개, 항목마다 1~1000자 |
| `judging` | 심사 기준, 평문. 0~4000자 |
| `draftMd` | 첫 초안 Markdown. 0~60000자 |
| `sourceUrls` | 읽은 주소. 0~20개, 항목마다 `http://` 또는 `https://`(소문자)로 시작하는 절대 주소, 2000바이트 이하 |
| `backend` | 이 brief를 만든 백엔드 이름(공통 형식) |
| `model` | 만든 모델 이름. 1~100자 |
| `generatedAt` | 만든 시각 |

- 멱등이다. 같은 본문을 다시 보내면 204이고 아무것도 바뀌지 않는다(저장 시각도 그대로). 다른 본문을 보내면 새 brief로 바뀌고 저장 시각이 갱신된다. 이미 brief가 있는 공모전에 다시 보내도 된다.
- 저장한 뒤 소유자가 다시 요청하면 그 공모전은 다시 기다림 목록에 나온다. 그 사이에 이전과 같은 본문을 보내면 바뀐 것이 없으므로 계속 기다림으로 남는다.

## PUT /api/runner/status

러너의 지금 상태를 보고한다. 성공하면 **204**. 본문은 16KiB 이하. 서버는 마지막 보고 하나(받은 시각과 함께)와 최근 실행 20개를 둔다.

러너는 상태가 바뀔 때마다(실행 시작·끝, 백엔드 전환, 로그인 만료) 그리고 쉬는 동안에도 **최소 10분마다** 보낸다. 대시보드는 마지막 보고를 받은 지 30분이 지나면 보고된 상태(예: 실행 중)를 믿지 않고 "<시각> 이후 보고 없음"으로 보여 준다. 한 번도 보고하지 않았으면 "아직 설정되지 않음"이다.

```json
{
  "backend": "deepseek",
  "model": "deepseek-chat",
  "state": "running",
  "contestId": "devpost:21345",
  "fallbackActive": true,
  "fallbackReason": "limit-reached",
  "cliSignedIn": true,
  "cliSignInExpiresAt": 1766000000000,
  "lastError": "Claude usage limit reached; resets at 15:00",
  "lastRun": {
    "at": 1764000300000,
    "contestId": "devpost:21000",
    "result": "ok",
    "backend": "claude-code",
    "model": "claude-sonnet-4-5",
    "error": ""
  }
}
```

| 필드 | 형식·제한 |
|---|---|
| `backend` | 지금 쓰는(쉬는 중이면 다음 실행에 쓸) 백엔드 이름 |
| `model` | 그 백엔드의 모델 이름. 0~100자, 모르면 `""` |
| `state` | `idle`(기다리는 공모전이 없거나 다음 실행을 기다림), `running`(공모전 하나를 처리 중), `error`(일을 할 수 없음, 이유는 `lastError`) |
| `contestId` | `running`이면 처리 중인 공모전 id, 그 밖에는 `null`. 요청 목록에 없는 id여도 받는다 |
| `fallbackActive` | 주 백엔드(`claude-code`) 대신 대체 백엔드를 쓰는 중이면 `true` |
| `fallbackReason` | `fallbackActive`가 `true`면 `limit-reached`(사용량 한도), `not-signed-in`(CLI 로그인 안 됨·만료), `error`(주 백엔드 오류), `other` 중 하나, `false`면 `null` |
| `cliSignedIn` | Claude Code CLI가 로그인되어 있으면 `true`, 아니면 `false`, 확인하지 못했으면 `null` |
| `cliSignInExpiresAt` | CLI 로그인 만료 시각, 모르면 `null`. 0보다 커야 한다(과거여도 받는다) |
| `lastError` | 마지막 오류, 평문. 0~2000자, 없으면 `""` |
| `lastRun` | 마지막으로 끝난 실행, 아직 없으면 `null`. 아래 표 |

`lastRun`:

| 필드 | 형식·제한 |
|---|---|
| `at` | 실행이 끝난 시각. 실행을 구분하는 키다: 처음 보는 `at`이면 실행 기록에 더하고, 이미 있는 `at`이면 기록은 그대로 둔다 |
| `contestId` | 처리한 공모전 id, 공모전 없이 끝난 실행이면 `null` |
| `result` | `ok`(brief 저장함), `failed`(실패, 이유는 `error`), `skipped`(할 일 없음·건너뜀) |
| `backend` | 그 실행에 쓴 백엔드 이름 |
| `model` | 그 실행의 모델 이름. 0~100자 |
| `error` | 실패 이유, 평문. 0~2000자, 없으면 `""` |

- 같은 본문을 다시 보내도 된다. 상태는 마지막 보고로 바뀌고(받은 시각만 갱신), 실행 기록은 `at`으로 중복 없이 남는다.

## 오류

본문은 평문 한 줄이다(`http.Error`).

| 상태 | 언제 | 본문 예 |
|---|---|---|
| 400 | 쿼리 `status`가 `pending`이 아님 | `status must be pending` |
| 400 | JSON 아님, 형식이 다른 필드, 허용되지 않은 `null`·빠진 필드, 모르는 필드, 뒤에 남는 데이터 | `body must be a contest brief`, `body must be a runner status` |
| 400 | 본문 크기 초과(brief 256KiB, 상태 16KiB) | `body too large` |
| 400 | 필드 제한 위반 | `invalid id`, `invalid summaryMd`, `invalid backend`, `invalid fallbackReason`, `invalid lastRun.at`, … (`invalid <필드>`) |
| 401 | 토큰 없음·모양 틀림·값 틀림 | `runner token required` |
| 403 | `Origin`이 서버 출처와 다름 | `cross-origin request rejected` |
| 404 | 러너 API 꺼짐(토큰 미설정·짧음) | `404 page not found` |
| 404 | brief `PUT`의 `id`를 소유자가 요청한 적 없음 | `unknown contest` |
| 405 | 위 세 경로에 다른 메서드 | `Method Not Allowed` |
| 500 | DB 오류 | `internal error` |

러너는 401·404(꺼짐)는 설정 문제로 보고 멈추고, 400은 고쳐야 하는 입력이므로 같은 본문으로 다시 보내지 않는다. 500과 연결 오류만 나중에 다시 시도한다.

## 예

```sh
curl -sS -H "Authorization: Bearer $DASHBOARD_RUNNER_TOKEN" \
  'http://100.88.225.5:8090/api/runner/contests?status=pending'

curl -sS -X PUT -H "Authorization: Bearer $DASHBOARD_RUNNER_TOKEN" \
  -H 'Content-Type: application/json' --data @brief.json \
  http://100.88.225.5:8090/api/runner/briefs

curl -sS -X PUT -H "Authorization: Bearer $DASHBOARD_RUNNER_TOKEN" \
  -H 'Content-Type: application/json' --data @status.json \
  http://100.88.225.5:8090/api/runner/status
```

## 변경 기록

- 2026-11-25: `PUT /api/runner/status` 추가. brief에 필수 필드 `backend` 추가(없으면 400). 공통 형식 절을 두고 Markdown 해석 범위(문단·코드 포함)를 바로 적음.
- 2026-11-25: 처음 작성(`GET /api/runner/contests`, `PUT /api/runner/briefs`).
