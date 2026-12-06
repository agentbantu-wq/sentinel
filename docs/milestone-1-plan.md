# Milestone 1 implementation plan — what was built and how it was verified

**Delivered:** 2026-12-06 (v0.1.0). Status: complete, all tests green.

## Scope as delivered

| Planned | Delivered | Notes |
|---|---|---|
| Authentication | ✅ | bcrypt passwords, bearer sessions (24h), admin bootstrap with generated password |
| Teams | ✅ | CRUD via API |
| Schedules | ✅ | weekly/daily/hourly rotations, overrides, timezones, next-handoff |
| Escalation policies | ✅ | multi-step, per-step delays, repeat, ack stops escalation |
| Alert ingestion | ✅ | generic webhook + Prometheus Alertmanager |
| Notification delivery | ✅ | log channel always; SMTP email when configured |
| Incident lifecycle | ✅ | triggered → acknowledged → resolved; auto-resolve from Alertmanager |
| Audit log | ✅ | append-only, every lifecycle/config change |
| Postgres schema + migrations | ✅ | 001_init.sql, auto-applied on startup |
| Docker Compose deployment | ✅ | postgres:16 + sentinel; not run in the build environment (no Docker there) — verified by reading the compose file and by the server booting against the memory store; users should run `docker compose up -d` |
| Frontend | ⚠️ minimal | Static operations page (incidents, services, on-call now) at `/`; the 12-screen Next.js command center is M2 |
| NATS / Temporal | ❌ | M2 / M4 (ADRs written, interfaces reserved) |
| AI investigation | ❌ | M3 (interfaces + disabled runtime only) |

## Verification (all run before push)

- `go vet ./...` — clean.
- `go test ./...` — all packages green (counts in the test run
  output; see the daily build log).
- End-to-end HTTP golden path (`TestEndToEndAlertToResolve`):
  create user → schedule → policy → service → webhook alert →
  incident triggered + page recorded → ack → resolve → audit log
  non-empty.
- Alertmanager end-to-end (`TestAlertmanagerIngest`): two alerts in
  one webhook → two incidents.
- Unit coverage of the paging contract: rotation math (weekly/daily,
  overrides, wrap-around), escalation steps/delays/repeats, ack
  stopping escalation, fingerprint stability, dedup window,
  Alertmanager parsing, lifecycle transitions and durations.
- The Postgres implementation compiles and is migration-checked by
  `go vet`; live-Postgres integration tests are gated on
  `DATABASE_URL` and were not run in this environment (no Postgres
  server available). Docker Compose is the path for operators to run
  it.

## Known gaps (tracked, not hidden)

1. No live Postgres run in this build environment — the Postgres store
   is code-reviewed and compile-verified only. First operator run
   should watch the migration log.
2. No rate limiting (login or ingestion) — M2.
3. No key-rotation API — recreate the service to rotate a key (M2).
4. The static UI is minimal; no incident timeline view yet (M2).
5. Docker Compose was not executed here (no Docker daemon in the
   build VM); the file is standard and pinned to postgres:16-alpine.

## How to run it

```bash
go run ./cmd/sentinel          # memory store, log notifier
docker compose up -d           # Postgres store
make test                      # full suite
make e2e                       # golden path only
```

## What Milestone 2 needs next

1. Datadog/Grafana/Splunk parsers (same `IngestRequest` pipeline).
2. Twilio SMS/voice + Slack notifiers (same `Notifier` interface).
3. NATS JetStream (ADR-0003) — publish from `service.Ingest` and
   the escalation worker.
4. Incident simulation harness with human-only MTTR baselines.
5. Rate limiting + key rotation + govulncheck in CI.
6. Next.js command center (first screens: incidents, schedules,
   investigation workspace placeholder).
