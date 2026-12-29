한국어 · [English](README.en.md) · [简体中文](README.zh.md) · [日本語](README.ja.md)

# dashboard

내가 쓰는 브라우저 시작화면. 검색창을 더블클릭하면 대시보드가 열린다.

<img src="docs/images/transition.webp" width="600" alt="시작화면의 검색창을 더블클릭해 대시보드를 열고 다시 돌아오는 화면">

캘린더, 할 일, 메일, 시간표, 식단, 공모전 공고를 위젯으로 띄운다. 위젯은 끌어서 옮기고 크기를 바꿀 수 있다. `/`나 Ctrl+K로 검색한다.

혼자 쓰는 거라 로그인이 없고 Tailscale 안에서만 열린다. 화면에 있는 일정과 공고는 가짜다.

## 실행

Node.js 22.12 이상이 필요하다.

```bash
npm --prefix web ci
npm --prefix web run demo
```

localhost:5173에서 가짜 데이터로 뜬다.

서버는 Go와 SQLite, 화면은 React. 자세한 기능은 [docs/features.md](docs/features.md). [MIT](LICENSE).
