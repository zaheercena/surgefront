# Dashboard

`serve` mounts the management UI when `SURGEFRONT_DASHBOARD` is an existing directory. Requests to `/dashboard` and `/dashboard/` are files from that directory. `/api/` stays on the control API. Other paths stay on the YAML proxy when `SURGEFRONT_PROXY_CONFIG` is set.

The UI is a Next.js static export in `web/`. Build it with Node, then point the process at the output:

```bash
cd web
npm install
npm run build
export SURGEFRONT_DASHBOARD="$PWD/out"
```

The export uses `basePath` `/dashboard` and a trailing slash. The Go process does not compile the UI and does not embed it. `web/node_modules` and `web/out` are build products.

## Authentication

There is no password and no server-side browser session. The sign-in form stores the API key in `sessionStorage` (`sf_api_key`) and sends `Authorization: Bearer` to the same origin. A key whose stored scopes do not include `control:read`, `control:write`, or `keys:manage` is rejected by the page. `control:write` and `keys:manage` imply `control:read` on the API even when that scope is absent from the stored list. Membership roles are displayed and edited. They do not authorize requests.

The theme choice is `localStorage` key `sf_theme`.

## What the pages show

Overview counts are the lengths of the control-plane lists, plus live waiting and admitted totals from `GET /api/v1/queues`, plus PostgreSQL and Redis from `GET /api/v1/ready`. A list that still has a cursor is shown as `100+`.

These values are labeled **Not collected** because the API does not record them:

- Total incoming requests
- Admitted request count
- Rejected request count
- Average waiting time
- Admission rate
- Proxy latency

Analytics draws the current waiting and admitted counts for each queue policy. `configured: false` means Redis has no queue for that policy yet. It is not a measured zero from a time series. Session ids are not listed.

Settings shows the current key and the process version. It does not write `SURGEFRONT_*` variables.

## Files and headers

The handler accepts `GET` and `HEAD`. A directory request serves `index.html`. Paths that leave the export directory are 404. There is no directory listing.

HTML responses set `Cache-Control: no-store`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: no-referrer`, and:

```text
default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'
```

`'unsafe-inline'` is required because the Next.js export includes inline bootstrap scripts. A script injection on this origin can read the API key from `sessionStorage`.
