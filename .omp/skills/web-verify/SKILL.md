---
name: web-verify
description: dashboard 웹(web/) 변경 후 완료 판정용 검증 네 가지(compile, test, lint, build)를 실행하고 결과를 보고할 때 사용.
---

# 웹 검증

`web/`를 바꿨으면 아래 네 가지가 모두 통과해야 완료다. 서브에이전트는 실행하지 않고, 부모가 통합 후 한 번 실행한다(같은 worktree의 `tsc`가 작성 중인 파일까지 컴파일한다).

## 실행

저장소 루트에서:

```bash
npm --prefix web run compile 2>&1 | tail -5
npm --prefix web test 2>&1 | grep -E "Tests|FAIL"
npm --prefix web run lint 2>&1 | grep -E "Checked|×|error|lint/"
npm --prefix web run build 2>&1 | tail -2
```

- `web/node_modules`가 없으면 먼저 `npm --prefix web ci`.
- lint는 biome이다. 오류가 있으면 출력 전체를 본다(`grep`이 규칙 설명을 잘라낸다).

## 포맷

저장소에 biome 포맷 설정이 없다. 기본값(탭)으로 포맷하면 기존 코드(공백 2칸, 120자, 작은따옴표)와 어긋나므로 포맷이 필요하면 옵션을 명시한다:

```bash
cd web && npx biome format --write --indent-style=space --indent-width=2 --line-width=120 --javascript-formatter-quote-style=single <파일>
```

## 화면 확인

- 개발 서버: `npm --prefix web run dev` → `http://localhost:5173/`. `/api`는 `DASHBOARD_API_PROXY`(배포된 대시보드의 HTTPS 주소, 커밋하지 않는 `web/.env.local`이나 환경변수에 둔다. 없으면 `dev`·`preview`가 안내와 함께 멈춘다)로 프록시되므로 **저장 동작은 실제 서버 데이터를 바꾼다.** 서버 없이 화면만 볼 때는 `npm --prefix web run demo`를 쓴다.
- 빌드 결과물 확인: `npm --prefix web run preview` (기본 4173).
- Go 서버는 `go run`으로 띄우지 않는다(바인드 주소가 운영 서버 전용). 핸들러는 `httptest`로 확인한다.

## 보고

- 통과한 명령과 테스트 개수만 보고한다. 브라우저로 보지 않았으면 화면은 미검증이라고 적는다.
- Node가 없어 실행하지 못했으면 미검증이라고 보고한다.
