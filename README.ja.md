[한국어](README.md) · [English](README.en.md) · [简体中文](README.zh.md) · 日本語

# dashboard

自分で使っているブラウザのスタートページ。検索ボックスをダブルクリックするとダッシュボードが開く。

<img src="docs/images/transition.webp" width="600" alt="スタートページの検索ボックスをダブルクリックしてダッシュボードを開き、また戻る画面">

カレンダー、ToDo、メール、時間割、食堂の献立、コンテストの募集情報をウィジェットで表示する。ウィジェットはドラッグで動かせて、大きさも変えられる。検索は `/` か Ctrl+K。

使うのは自分だけなのでログインはなく、Tailscale の中でしか開けない。画面に映っている予定と募集情報はダミー。

## 実行

Node.js 22.12 以上が必要。

```bash
npm --prefix web ci
npm --prefix web run demo
```

localhost:5173 にダミーデータで立ち上がる。

サーバーは Go と SQLite、画面は React。機能の詳細は [docs/features.md](docs/features.md)（韓国語）。[MIT](LICENSE)。
