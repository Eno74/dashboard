---
name: deploy
description: dashboard를 서버에 배포할 때 사용. 사전 점검, scripts/deploy.ps1 실행, 배포 후 확인 절차.
---

# 서버 배포

배포는 사용자가 요청할 때만 한다. 커밋·푸시도 요청이 있을 때만 한다(배포와 별개). 예외: "출시"는 검증 → (필요 시) `security-reviewer` → 커밋 → 푸시 → 배포를 한 번에 요청한 것이다(`AGENTS.md` '코드 규칙'). 앞 단계가 실패하면 거기서 멈춘다.

## 사전 점검

1. 변경 범위에 맞는 검증을 통과했는지 확인한다.
   - `web/` 변경: `web-verify` skill의 네 가지.
   - Go 변경(`cmd/server/`, `internal/`): `gofmt -l .`(빈 출력), `go vet ./...`, `go test ./...`.
2. `git status --short`로 배포될 작업 트리 상태를 사용자에게 알린다. 스크립트는 **커밋 여부와 관계없이 현재 작업 트리**를 빌드한다.
3. 비밀값은 다루지 않는다. 스크립트는 `.env`를 읽거나 올리지 않고, 서버의 `server.env`·`dashboard.db`를 건드리지 않는다.

## 실행

Windows PowerShell에서 저장소 루트 기준:

```powershell
powershell -ExecutionPolicy Bypass -File scripts/deploy.ps1
# PowerShell 7: pwsh -File scripts/deploy.ps1
```

배포할 곳은 저장소에 없다. 커밋하지 않는 `scripts/deploy.env`(`scripts/deploy.env.example`을 복사) 또는 같은 이름의 환경변수에서 읽고, 인자를 주면 인자가 앞선다. worktree마다 파일이 따로이므로 여러 worktree에서 배포하면 환경변수가 편하다.

|값|인자|뜻|
|---|---|---|
|`DASHBOARD_DEPLOY_SSH_HOST`|`-SshHost`|ssh 대상 `<계정>@<서버>`|
|`DASHBOARD_DEPLOY_DIR`|`-RemoteDir`|서버의 서비스 디렉터리(절대 경로, 유닛의 `WorkingDirectory`)|
|`DASHBOARD_DEPLOY_BINARY`|`-Binary`|그 디렉터리의 서버 실행 파일 이름(유닛의 `ExecStart`)|

하나라도 없으면 빠진 이름을 알려 주고 빌드 전에 멈춘다. 값을 추측해 넣지 말고 사용자에게 요청한다. `-Unit dashboard -GoArch amd64`는 기본값이 있다.

스크립트 순서:
1. `npm --prefix web run build` → `web/dist`
2. `GOOS=linux CGO_ENABLED=0 go build ./cmd/server` (SQLite 드라이버가 순수 Go라 교차 빌드 가능)
3. `<Binary>.new`, `web/dist.new`로 업로드 → ssh 한 번으로 교체 → `sudo -n systemctl restart dashboard` → `systemctl is-active`

중간 단계가 실패하면 스크립트가 예외로 멈추고, 실행 중인 버전은 그대로다.

## 배포 후

- 성공 출력: `deployed to <계정>@<서버>:<RemoteDir> (dashboard restarted)`.
- 확인 주소: `https://<서버>.<tailnet>.ts.net` (tailnet 기기에서만 열리고 로그인 화면이 없다. 공개 주소는 없다). 정적 앱은 서비스 워커가 캐시하므로 새로고침 두 번 또는 강력 새로고침이 필요할 수 있다.
- 서버는 `tailscale serve`의 연결만 받는다. 서버 안에서 `curl http://<서버의 tailnet 주소>:8090/`으로 확인하면 연결이 바로 닫히는 것이 정상이며, 확인은 tailnet 주소로 한다.
- 웹을 되돌려야 하면 직전 빌드가 서버의 `<RemoteDir>/web/dist.old`에 남아 있다. 서버 바이너리 이전 버전은 남지 않는다.

## 문제

- ssh/scp 실패: tailnet 연결과 `ssh <계정>@<서버>` 키 인증을 먼저 확인한다.
- `systemctl is-active` 실패: 사용자에게 `journalctl -u dashboard -n 50` 확인을 요청한다. 로그에 비밀값이 섞일 수 있으니 출력 전체를 보고에 붙이지 않는다.
- 캘린더 403: 이 계정의 refresh token이 없거나 만료됐다. 위젯의 'Google 캘린더 연결'로 다시 동의한다(`docs/architecture.md` 'Google 캘린더 연결 설정').
- 모든 주소가 403 `tailnet login not allowed`: 그 기기의 tailnet 로그인이 `server.env`의 `DASHBOARD_TAILNET_LOGINS`에 없거나 태그된 기기다.
