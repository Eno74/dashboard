# dashboard

브라우저 시작화면에서 검색창을 더블클릭하면 일정, 할 일, 메일, 시간표를 모아 둔 대시보드로 넘어가는 개인용 홈페이지입니다.

<p align="center">
  <a href="docs/images/transition.webp"><img src="docs/images/transition.webp" width="600" alt="시작화면에서 검색창을 더블클릭하면 별 사이를 지나 대시보드가 열리고, 다시 더블클릭하면 돌아오는 화면"></a>
</p>

## 주요 기능

- **시작화면**: 시계, 날씨, Google 검색, 바로가기. 한 번 열어 두면 서버가 꺼져 있어도 뜹니다.
- **위젯 대시보드**: 위젯을 끌어서 옮기고 크기를 바꾸며, 여러 페이지로 나눌 수 있습니다.
- **일정과 메일**: Google 캘린더를 보고 고칩니다. 메일은 Gmail, Outlook, 네이버, IMAP을 읽기 전용으로 모아 봅니다.
- **학교**: 수강신청확인서 파일로 시간표를 만들고, 과목을 누르면 강의실 페이지가 열립니다.
- **공모전**: 국내외 사이트 열 곳의 공고를 모아 같은 공고는 하나로 합칩니다.
- **빠른 검색과 테마**: `/` 또는 Ctrl+K로 링크, 할 일, 메모, 화면을 찾고, 색과 밝기를 바꿉니다.

<table>
  <tr>
    <td align="center"><a href="docs/images/dashboard.webp"><img src="docs/images/dashboard.webp" width="400" alt="달력, 할 일, 식단, 공모전, 메일 위젯이 놓인 어두운 대시보드"></a><br>대시보드</td>
    <td align="center"><a href="docs/images/dashboard-light.webp"><img src="docs/images/dashboard-light.webp" width="400" alt="같은 대시보드에 밝은 '낮' 테마를 적용한 화면"></a><br>밝은 테마</td>
  </tr>
</table>

화면의 일정, 메일, 공고는 모두 지어낸 예시입니다.

## 왜 이렇게 만들었나

학교 사이트와 캘린더를 따로 열지 않고 오늘 할 일을 한 화면에서 보려고 만들었습니다. 혼자 쓰는 서비스라 로그인 화면을 없애고 Tailscale 사설망 안에서만 열리게 했습니다.

만들면서 어려웠던 점은 다음과 같습니다.

- **전환이 자연스러워 보이게 하기**: 별의 꼬리를 미리 그려 두고 따로 확대했더니 꼬리가 별 위를 미끄러졌습니다. 지금은 별마다 0.2초 전 위치에서 현재 위치까지를 프레임마다 그려, 카메라가 빠를 때만 길어지고 도착하면 사라집니다.
- **로그인 없이 접속자 확인하기**: Tailscale이 붙이는 사용자 헤더는 같은 컴퓨터의 다른 프로그램이 꾸며낼 수 있습니다. 그래서 서버는 연결을 받을 때 상대 소켓의 주인을 확인하고, Tailscale이 보낸 연결이 아니면 읽지 않고 닫습니다.
- **재시도가 장애를 키우지 않게 하기**: Firefox에서 동시에 보낸 요청이 한꺼번에 실패하면 전체 새로 고침이 1분에 수천 번 반복됐습니다. 재시도를 한 줄로 세우고, 장애 뒤 전체 새로 고침은 1분에 한 번으로 줄였습니다.
- **공식 API가 없는 연동 다루기**: 학교 사이트처럼 언제든 바뀔 수 있는 곳은 연동마다 코드를 나눴습니다. 하나가 깨지면 그 위젯만 마지막 자료와 오류를 보여 줍니다.

## 기술 스택과 구조

| 영역 | 사용한 것 |
|---|---|
| 웹 | React, TypeScript, Vite, react-grid-layout, WebGL, 서비스 워커 |
| 서버 | Go 표준 `net/http`, SQLite |
| 운영 | Linux, systemd, Tailscale |
| 검사 | Vitest, Biome, `go test`, GitHub Actions |

```text
web/         시작화면, 대시보드, 위젯
cmd/server/  HTTP 서버와 라우트
internal/    캘린더, 메일, 공모전 같은 기능별 Go 패키지
docs/        기능, 구조, 데이터 모델 문서
```

브라우저는 저장해 둔 자료를 먼저 보여 주고 서버에서 새 자료를 받습니다. API 키와 OAuth 토큰은 서버에만 둡니다.

## 예시 데이터로 실행하기

Node.js 22.12 이상이 필요합니다. Go 서버와 계정 연결은 필요 없습니다.

```bash
git clone https://github.com/Eno74/dashboard.git
cd dashboard
npm --prefix web ci
npm --prefix web run demo
```

`http://localhost:5173`을 열고 검색창을 더블클릭하세요. 바꾼 내용은 메모리에만 남아 다시 실행하면 사라집니다. 메일 위젯은 메일 화면(`#/mail`)을 한 번 열면 채워집니다. 날씨는 Open-Meteo에서, 바로가기 아이콘은 각 사이트나 Google에서 받아 옵니다.

## 문서

- [기능과 사용법](docs/features.md): 기능별 동작, 데이터 출처, 배치 설정, 개발과 검사 방법
- [구조](docs/architecture.md): 모듈 경계, API, 인증, 환경변수, 배포
- [데이터 모델](docs/data-model.md): 저장하는 자료와 브라우저 캐시

## 라이선스

[MIT](LICENSE). 사용한 오픈소스의 고지는 [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt)에 있습니다.
