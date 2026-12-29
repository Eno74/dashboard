[한국어](README.md) · [English](README.en.md) · 简体中文 · [日本語](README.ja.md)

# dashboard

我自己用的浏览器起始页。双击搜索框，就会打开仪表盘。

<img src="docs/images/transition.webp" width="600" alt="在起始页双击搜索框打开仪表盘，再返回起始页">

日历、待办、邮件、课程表、食堂菜单和竞赛公告都做成了小组件，可以拖动，也可以调整大小。按 `/` 或 Ctrl+K 搜索。

只有我一个人用，所以没有登录，只能在 Tailscale 网络里打开。画面中的日程和公告都是假的。

## 运行

需要 Node.js 22.12 或更高版本。

```bash
npm --prefix web ci
npm --prefix web run demo
```

启动后打开 localhost:5173，里面用的是假数据。

服务器用 Go 和 SQLite，界面用 React。详细功能见 [docs/features.md](docs/features.md)（韩语）。[MIT](LICENSE)。
