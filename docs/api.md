# API reference (Milestone 1)

Base URL: `http://localhost:8080`. All responses are JSON.
Errors are `{"error": "..."}` with an appropriate HTTP status.

## Authentication

| Endpoint | Auth | Description |
|---|---|---|
| `POST /api/v1/auth/login` | — | `{email, password}` → `{token, expires_at, user}` |
| `POST /api/v1/auth/logout` | Bearer | Deletes the session token |
| `GET /healthz` | — | `{"status":"ok"}` (503 if the store is unreachable) |

Authenticated requests send `Authorization: Bearer <token>`.
The bootstrap admin is created on first start (see server log).

## Ingestion (service integration key, not a user token)

Send `X-Sentinel-Key: <integration-key>`.

| Endpoint | Body | Response |
|---|---|---|
| `POST /api/v1/ingest/generic` | `{service?, title, summary?, severity?, source?, labels?}` | `202 {alert_id, incident_id?, deduplicated, resolved}` |
| `POST /api/v1/ingest/alertmanager` | Alertmanager webhook payload | `202 {results: [...]}` |

- `severity` is normalized: `critical|crit|p1|sev1` → critical;
  `info|low|p3|p4` → info; anything else → warning.
- A repeat of the same fingerprint within 10 minutes is deduplicated:
  `deduplicated: true`, occurrence count +1, no new page.
- An Alertmanager alert with `status: "resolved"` auto-resolves the
  matching incident (`resolved: true`).
- Sample payloads: `examples/sample-alerts/`.

## Resources (all require a bearer token)

### Users (creating users requires admin)

- `GET /api/v1/users` — list (password hashes stripped)
- `POST /api/v1/users` — `{name, email, phone?, role?, password}`

### Teams

- `GET /api/v1/teams`
- `POST /api/v1/teams` — `{name, description?, member_ids?}`

### Services

- `GET /api/v1/services`
- `POST /api/v1/services` — `{name, description?, team_id?, escalation_policy_id}` → includes `integration_key` (shown once in full; store it)

### Schedules

- `GET /api/v1/schedules`
- `POST /api/v1/schedules` — `{name, timezone, rotations: [{name, type: weekly|daily|hourly, participants: [userIds], start, shift_hours}]}`
- `GET /api/v1/schedules/{id}/oncall` — `{user_id, user, next_handoff, as_of}`
- `POST /api/v1/schedules/{id}/overrides` — `{user_id, start, end}`

### Escalation policies

- `GET /api/v1/policies`
- `POST /api/v1/policies` — `{name, steps: [{delay_minutes, targets: [{type: user|schedule|team, id}]}], repeat?}`

### Alerts & incidents

- `GET /api/v1/alerts?service_id=&limit=` (default 100, max 500)
- `GET /api/v1/incidents?status=&limit=`
- `GET /api/v1/incidents/{id}` — `escalation_step` is the index of the
  *next* step to fire (0 = no step fired yet; after step 0 fires it reads
  1). `next_escalation_at` is null when no further step is due (acked,
  resolved, or policy exhausted).
- `POST /api/v1/incidents/{id}/ack` — acknowledges (stops escalation)
- `POST /api/v1/incidents/{id}/resolve`
- `GET /api/v1/incidents/{id}/notifications`
- `GET /api/v1/incidents/{id}/timeline` — `{"incident": {...},
  "events": [{at, kind, actor, text}], "time_to_ack_seconds"?,
  "time_to_resolve_seconds"?}`; events are audit events for the incident
  plus its notifications, oldest first.
- `GET /api/v1/audit?limit=` — returns `{"events": [...]}` newest first;
  each event has `id`, `actor`, `action`, `entity_type`, `entity_id`,
  `detail`, `created_at`.

### Storms & simulation

- `GET /api/v1/storms` — `{"storms": [{service_id, service_name,
  alert_count, distinct_fingerprints, max_severity, first_seen_at,
  last_seen_at}]}`. A storm is ≥5 firing alerts from one service in 10
  minutes (deterministic; see `internal/storm`).
- `POST /api/v1/policies/{id}/simulate` — body `{"at": "<RFC3339>"}` (or
  empty for now). Returns the exact page sequence for an alert fired at
  that time: `{"policy_id", "policy_name", "simulated_at", "steps":
  [{step, fire_at, delay_minutes, targets: [{type, id, name,
  on_call_user_id?, on_call_user?}]}]}`. Dry run: writes nothing,
  notifies nobody, uses the same escalation math as the live path.

### AI (Milestone 3 — disabled in M1)

- `POST /api/v1/ai/investigate/{id}` — always `503` with an
  explanation. The endpoint exists so M3 clients can be written
  against a stable contract.

## The static UI

`GET /` serves `web/index.html`: sign in, see active incidents,
services, and who is on call now. Acknowledge/resolve buttons call
the API above.
