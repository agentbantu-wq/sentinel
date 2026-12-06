# Architecture

## Overview

Sentinel is a **modular monolith** in Go (see
[ADR-0001](adr/0001-modular-monolith.md)). One binary, one PostgreSQL
database, clear bounded contexts with explicit interfaces. Services are
extracted only when scale or operational requirements justify it.

```
                         ┌─────────────────────────────────┐
                         │        HTTP API + static UI     │
                         │        (internal/httpapi)       │
                         └──────────────┬──────────────────┘
                                        │
                         ┌──────────────▼──────────────────┐
                         │   Service layer (orchestration) │
                         │   internal/service              │
                         └──────┬──────────┬───────┬───────┘
                                │          │       │
              ┌─────────────────▼──┐ ┌─────▼───┐ ┌─▼─────────────┐
              │ schedule           │ │escalation│ │ alert         │
              │ (who is on call)   │ │(who gets │ │ (normalize,   │
              │ pure time math     │ │ paged)   │ │ fingerprint,  │
              └────────────────────┘ │ pure     │ │ dedupe)       │
                                     │ policy   │ └───────────────┘
                                     │ math     │
                                     └──────────┘
              ┌─────────────────▼──┐ ┌─────▼───┐ ┌─▼─────────────┐
              │ incident           │ │notify   │ │ ai (M3)       │
              │ (lifecycle state   │ │(channels│ │ provider-      │
              │  machine)          │ │ log/email│ │ agnostic      │
              └────────────────────┘ │ sms/slack│ │ runtime)      │
                                     │ M2)     │ └───────────────┘
                                     └──────────┘
              ┌─────────────────▼──┐ ┌─────▼─────────────┐
              │ storm              │ │ httpapi additions │
              │ (≥5 firing alerts │ │ timeline, storms, │
              │ /service/10min,   │ │ policy simulator —│
              │ pure rules)        │ │ dry-run, same math│
              └────────────────────┘ │ as escalation     │
                                     └───────────────────┘
                         ┌──────────────▼──────────────────┐
                         │   Store interface               │
                         │   MemoryStore | PostgresStore   │
                         └─────────────────────────────────┘
```

## Request flows

### Alert ingestion (the paging path — deterministic, no AI)

```
monitoring ──POST /ingest/generic (X-Sentinel-Key)──▶ httpapi
  ──▶ service.Ingest
    ├─▶ alert.Fingerprint + dedup check (10-min window)
    │     └─ repeat → occurrence count +1, no new page
    ├─▶ store: create Alert + Incident (triggered)
    ├─▶ escalation.FirstDue → incident cursor set
    ├─▶ service.fireStep(step 0): resolve targets
    │     ├─ schedule.OnCallAt → current responder
    │     └─ notify.Dispatcher → log (+email if configured)
    └─▶ audit: incident.triggered, escalation.step-fired
```

### Escalation (background worker)

```
worker ticker (15s) ──▶ service.ProcessEscalations
  ──▶ for each triggered incident: escalation.Next(policy, inc, now)
    ├─ not due → skip
    ├─ due → fireStep(step): notify targets, advance cursor
    └─ acked/resolved → never escalates (checked first)
```

### Acknowledgement / resolution

```
POST /incidents/{id}/ack ──▶ incident.Acknowledge (state machine)
  └─▶ clears NextEscalationAt → worker skips it forever
POST /incidents/{id}/resolve ──▶ incident.Resolve
```

## Data model

See `internal/model/model.go` and
`internal/store/migrations/001_init.sql`. Core tables: users, teams,
services, schedules, overrides, escalation_policies, alerts, incidents,
notifications, audit_events, sessions. Nested structures (rotations,
steps, labels) are JSONB.

Key invariants:

- An incident's `EscalationStep` + `NextEscalationAt` are the single
  source of truth for paging state. The worker is stateless.
- The audit log is append-only; there is no update/delete code path.
- Integration keys authenticate ingestion per service and are the only
  credential with that scope.
- Session tokens are stored as SHA-256 hashes, never in plaintext.

## Configuration

All configuration is environment variables (see `cmd/sentinel/main.go`
header and `.env.example`). The server starts with zero configuration
(memory store, log notifier, AI disabled) and pages correctly in that
mode — by design.

## Event streaming, workflows, AI (future)

- **NATS JetStream** (ADR-0003) is the planned event backbone for
  M2+: alert events, escalation events and audit events published to
  subjects; consumers (AI workers, notification fan-out) subscribe.
  M1 uses direct function calls; the service layer is the seam where
  publishing will be added without changing callers.
- **Temporal** is the planned workflow engine for M4 remediation
  runbooks (durable, resumable, approval-gated). M1 remediation does
  not exist.
- **AI runtime** (ADR-0004) is interfaces-only in M1. The provider
  interface (`internal/ai`) is the contract M3 implementations target.
  The paging path does not import it.

## Observability

- Structured log lines for every page, escalation step and worker error.
- `/healthz` reports store reachability.
- OpenTelemetry instrumentation is Milestone 2 (the server already
  emits the log fields OTel spans will carry: incident_id, service,
  severity, step).

## Failure modes

| Failure | Behaviour |
|---|---|
| LLM provider down / unconfigured | Nothing changes: paging, escalation and notification are independent of AI. `/ai/investigate` returns 503. |
| SMTP down / unconfigured | Email notifier logs the page instead of failing; the log channel still delivers the record. |
| Worker process dies | Step 0 still pages synchronously at ingestion. Later steps resume when the worker restarts; the incident cursor is durable. |
| Postgres down | `/healthz` reports degraded; ingestion fails fast with 500 rather than silently dropping alerts. |
| Clock skew | Escalation is time-driven; run NTP. Steps fire late, never early, under skew. |

## Threat model

See [docs/threat-model.md](threat-model.md).
