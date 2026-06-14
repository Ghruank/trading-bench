# frontend/leaderboard

**Framework:** SvelteKit (TypeScript, `adapter-node`) + D3

Real-time leaderboard dashboard for trading-bench, styled as a Bloomberg-terminal
× htop monitor: IBM Plex Mono everywhere, amber accent, zero border-radius,
dense terminal layout. Streams live data from `leaderboard-api`.

## Routes

| Route | Description |
|---|---|
| `/` | Live leaderboard table, sparkline, event feed, platform stats |
| `/submission/[id]` | Drill-down: composite score, score-breakdown bars, profile comparison, D3 latency histogram, correctness detail |

## Data flow

- **REST** `GET ${PUBLIC_API_URL}/api/v1/leaderboard` seeds the table on load;
  `GET .../api/v1/submission/{id}` powers the drill-down.
- **WebSocket** `${PUBLIC_WS_URL}` streams typed frames (`src/lib/ws.ts`):
  - `{type:"leaderboard", data:[...]}` → replace the store (initial + on every
    `leaderboard` ZSET change pushed by the backend).
  - `{type:"status_update", ...}` → prepend to the event feed.
  - Auto-reconnect with exponential backoff `[1,2,4,8,16,30]s`, reset on connect.

## Structure

```
src/
  app.css                     design tokens + global styles (the whole design system)
  lib/
    stores/leaderboard.ts     types + stores (leaderboard, eventFeed, connected, activeRun)
    ws.ts                     WebSocket client + reconnect
    format.ts                 latency/score/badge helpers
    components/
      Header.svelte           shared header: live dot, stats, UTC clock
      SparkLine.svelte        canvas oscilloscope (p99, last 60s)
      LatencyHistogram.svelte D3 percentile curve (log x-axis)
  routes/
    +layout.svelte            imports app.css
    +page.svelte              main leaderboard
    submission/[id]/+page.svelte  drill-down
```

## Config (env vars — `.env`)

| Variable | Default | Notes |
|---|---|---|
| `PUBLIC_WS_URL` | `ws://localhost:8090/ws/leaderboard` | inlined at build time (`$env/static/public`) |
| `PUBLIC_API_URL` | `http://localhost:8090` | inlined at build time |

## Local dev

```bash
npm install
npm run dev     # http://localhost:5173
```

Port **5173** matches `leaderboard-api`'s default `CORS_ORIGIN`, so the REST CORS
header and the WebSocket origin check both pass out of the box.

## Build / run

```bash
npm run build   # adapter-node → build/
node build      # serves on :3000
# or: docker build -t leaderboard-frontend . && docker run -p 3000:3000 leaderboard-frontend
```

## Notes / known gaps

- The dockerized build serves on **:3000**, but `leaderboard-api` only allows
  origin `http://localhost:5173` by default — to run the container against the
  backend, set the backend's `CORS_ORIGIN` to the frontend origin. The intended
  local-dev path is `npm run dev` on 5173.
- **Platform stats**: `leaderboard-api` returns a bare array with no metadata
  block, so `Total Runs` and `Avg P99` are derived client-side from the
  leaderboard, `Bot Workers` is the fleet constant (4), and `Orders Sent` shows
  `—` (not exposed by the API).
- **SparkLine** self-drives a mean-reverting random walk for visual life and
  also accepts real points via `addPoint()` (fed the active run's p99 as
  snapshots arrive) — per the spec, full per-tick latency streaming would come
  from a dedicated WS channel.
