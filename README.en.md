[한국어](README.md) · English · [简体中文](README.zh.md) · [日本語](README.ja.md)

# dashboard

The browser start page I use. Double-click the search box and a dashboard opens.

<img src="docs/images/transition.webp" width="600" alt="Double-clicking the search box on the start page to open the dashboard, then going back">

It shows my calendar, to-dos, mail, class timetable, cafeteria menu and contest listings as widgets. Widgets can be dragged around and resized. Press `/` or Ctrl+K to search.

I'm the only user, so there is no login and it only opens inside Tailscale. The events and contests in the picture are fake.

## Running it

You need Node.js 22.12 or later.

```bash
npm --prefix web ci
npm --prefix web run demo
```

It comes up at localhost:5173 with fake data.

The server is Go and SQLite, the front end is React. Features are described in [docs/features.md](docs/features.md) (in Korean). [MIT](LICENSE).
