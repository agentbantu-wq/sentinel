# ADR-0001: Modular monolith first

- **Status:** Accepted (2026-12-06)
- **Context:** Sentinel needs to ship a working on-call platform fast
  and stay operable by a small team. The vision mentions many
  technologies (NATS, Temporal, pgvector, Next.js) that tempt a
  microservices design from day one.
- **Decision:** Build a modular monolith in Go. One binary, one
  PostgreSQL database. Bounded contexts are Go packages with explicit
  interfaces (`Store`, `Notifier`, `Provider`, `Runtime`); packages
  communicate through those interfaces, never through shared mutable
  state or direct SQL outside `internal/store`.
- **Consequences:**
  - Positive: single deployable, single database to back up, tests run
    in-process, no distributed-systems failure modes in M1.
  - Positive: extraction is straightforward later — each package
    already has the interface a service boundary needs.
  - Negative: a bug can crash the whole binary (mitigated: the paging
    path is small, pure, and heavily tested; the worker is a separate
    goroutine, not a separate process).
  - Negative: horizontal scaling is limited to running more identical
    binaries behind a load balancer with a shared database (fine for
    M1–M2; leader election for the escalation worker is Milestone 5).
- **Alternatives considered:** microservices from the start (rejected:
  operational overhead with no scale evidence); serverless (rejected:
  paging must not depend on cold starts or provider uptime).
