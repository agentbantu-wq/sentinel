# ADR-0003: Event-driven via NATS JetStream (planned, M2)

- **Status:** Proposed (2026-12-06) — not yet implemented in M1.
- **Context:** As Sentinel grows (AI workers, notification fan-out,
  audit consumers, multi-instance deployment), direct function calls
  between modules become a bottleneck: a slow consumer blocks
  ingestion, and a crashed worker loses in-flight work.
- **Decision:** Adopt NATS JetStream as the event backbone in
  Milestone 2, with these subjects:
  - `sentinel.alert.received` — every normalized alert
  - `sentinel.incident.*` — triggered / acknowledged / resolved
  - `sentinel.escalation.step-fired` — every paging step
  - `sentinel.audit.*` — audit events for external consumers
  - `sentinel.ai.investigation.*` — agent work items and results (M3)
  - Delivery is at-least-once with idempotent consumers (the incident
    cursor is the dedup key); dead-letter subjects capture poison
    messages; consumers track lag as a health metric.
- **Consequences:**
  - Positive: ingestion never blocks on AI or notification fan-out;
    workers scale independently; the audit trail gains an external feed.
  - Positive: NATS is a single small binary, embeddable, and fits the
    self-hosted story better than Kafka.
  - Negative: adds an operational dependency. Mitigation: M1 ships
    without it; M2 makes it optional (in-process delivery remains the
    fallback when NATS is not configured, and paging never depends on
    it — ADR-0002 still holds).
  - Negative: event ordering across subjects is not guaranteed;
    consumers must be written accordingly (state transitions are
    validated by the incident state machine, not by arrival order).
- **Alternatives considered:** Kafka (rejected: too heavy to operate
  for the target user); Postgres LISTEN/NOTIFY (rejected: no durable
  delivery, no replay); Temporal as the bus (rejected: wrong tool —
  Temporal is for workflows, M4, not event fan-out).
