# Expense Tracker backend

Go API for the Finny app (Chi router, Postgres, SMTP for email, S3 for photos).

## Remote configuration (change things without releasing the app)

The server keeps a small key/value table, **`app_config`** (`key TEXT PRIMARY KEY`, `value JSONB`, `updated_at`).
The app downloads it from the public endpoint `GET /api/v1/config`, caches it on the phone for 24 hours and
refreshes it at every start, so a changed row reaches users the next time they open the app. Changes need no
deploy and no new app version. Rows are changed with plain SQL (see the examples below).

| Table | Key | Used by | What it controls |
|---|---|---|---|
| `app_config` | `theme` | the app | colours of the dashboard, tab bar, profile, reports and pending screens |
| `app_config` | `app_version` | the app | the "Update available" prompt (latest / minimum version, Play Store link, message) |
| `app_config` | `email_theme` | report emails | brand name, colours and footer of the email |
| `app_config` | `email_template` | report emails | the whole email HTML (optional; the built-in file is used when absent) |
| `report_schedules` | one row per schedule | `/reports/*` and the daily n8n job | each user's automatic reports (frequency, on/off, next run) |

### `theme`
```json
{"accent":"#1F6F54","bg":"#F5F3EE","ink":"#14201B","income":"#2E8B57","expense":"#C0392B",
 "onInkIncome":"#7FE0AE","onInkExpense":"#FF9B8E","onInkMuted":"#9FB8AA"}
```
`accent` buttons, active tab, switches. `bg` screen background. `ink` the dark balance card. `income` / `expense`
list amounts. `onInk*` text colours on the dark card. Only `#RRGGBB` values are accepted; anything else is
ignored and the app's built-in colour is used. Missing keys keep their built-in value.
Screens not listed above (login, register, transactions list, add/edit) still use fixed colours.

```sql
UPDATE app_config SET value = value || '{"accent":"#0F766E"}'::jsonb, updated_at = NOW() WHERE key = 'theme';
```

### `app_version` (update prompt)
```json
{"latest":"1.19.0","min":"","store_url":"https://play.google.com/store/apps/details?id=com.ogom.FunckyExpenseTracker",
 "message":"A new version of Finny is available."}
```
- The app compares its own version with `latest`. If it is older, it shows "Update available" with a button that opens `store_url`; the user can dismiss it.
- If the app is older than `min`, the prompt cannot be dismissed (forced update). Leave `min` empty for no forced update.
- Set `latest` only **after** the new version is live on Google Play, otherwise people are sent to a version they cannot install yet.

```sql
UPDATE app_config SET value = value || '{"latest":"1.19.0"}'::jsonb, updated_at = NOW() WHERE key = 'app_version';
```

### `email_theme` (report emails)
```json
{"brand":"Finny","accent":"#1F6F54","ink":"#14201B","bg":"#F5F3EE","card":"#FFFFFF",
 "income":"#2E8B57","expense":"#C0392B","muted":"#6B7A72","footer":"Sent by Finny. Manage email reports in Profile > Email Reports."}
```
Same idea as `theme`: any key you leave out keeps its built-in value.

### `email_template` (report emails)
The built-in email lives in **`internal/domain/report/templates/report_email.html`** (embedded in the binary).
A database row takes priority over it:

```sql
-- override with your own HTML (a Go html/template; the list of fields is in the comment at the top of the file)
INSERT INTO app_config (key, value) VALUES ('email_template', to_jsonb($t$<html>... your HTML ...</html>$t$::text))
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW();

-- go back to the built-in file
DELETE FROM app_config WHERE key = 'email_template';
```
If the stored template is empty, has a syntax error or fails to render, the built-in file is used and the error is
logged (`email_template from app_config failed`), so a bad edit never stops reports. The email shows the totals,
spending per category, the 10 biggest expenses and the 10 biggest income items of the period.

### `report_schedules` (automatic reports)
One row per schedule: `id`, `user_id`, `frequency` (`weekly` / `monthly` / `yearly`), `enabled`, `next_run_at`.
A user can have up to 10 (for example monthly on the 1st and monthly on the 11th). Monthly and yearly schedules
must start on day 1 to 28. The app manages them through `GET/POST /reports/schedules` and
`PATCH/DELETE /reports/schedules/{id}`.

A daily n8n workflow ("Finny Scheduled Email Reports") calls `POST /api/v1/internal/reports/run-due` with the
header `X-Internal-Key: <INTERNAL_API_KEY>`. Each due schedule sends its report for the period that just ended and
moves `next_run_at` forward. A failed send leaves `next_run_at` untouched, so the next day's run retries it.

```sql
UPDATE report_schedules SET enabled = FALSE WHERE id = 3;   -- pause one schedule
```

## Environment variables
`APP_ENV`, `PORT`, `DB_URL`, `JWT_SECRET`, `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM`,
`AWS_REGION`, `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_S3_BUCKET`, `PROFILE_IMAGE_MAX_SIZE_MB`,
and `INTERNAL_API_KEY` (guards `/api/v1/internal/*`; the internal routes stay disabled when it is empty).
See `.env.example`.

## Database migrations
Files in `internal/database/migrations` (golang-migrate format). The server does not run them itself: apply the
new `*.up.sql` files to the database before deploying a version that needs them.
## Finny (MCP server)

`cmd/mcp` is a remote MCP server (Streamable HTTP at `/mcp`, public URL `https://finny.ogom.in`) with its own
OAuth 2.1 login (dynamic client registration + PKCE), so any MCP client can connect and sign in with an
ExpenseTracker account. It calls this API over the internal network at `BACKEND_URL` (default `http://backend:8090`).

Env: `FINNY_SECRET` (required, 32+ chars; Finny deliberately does not get `JWT_SECRET`), `FINNY_PUBLIC_URL`, `FINNY_PORT` (8091),
`BACKEND_URL`, `FINNY_DATA_DIR` (`/data`, holds `revoked.json`). Sessions last 7 days from last use (the API's refresh window).
Run locally: `FINNY_SECRET=$(openssl rand -hex 32) go run ./cmd/mcp`. Rotating `FINNY_SECRET` signs everyone out of Finny only;
the `sign_out_everywhere` tool revokes one user's AI sessions.
