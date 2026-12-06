# Roadmap

Milestones are sequential and each one ships working, tested code.
Nothing is marked done until its tests pass and its docs are updated.

## Milestone 1 — Functional GoAlert replacement ✅ v0.1.0 (2026-12-06)

- [x] Authentication (bcrypt passwords, bearer sessions, admin bootstrap)
- [x] Teams and users
- [x] Schedules: weekly/daily/hourly rotations, overrides, timezones
- [x] Escalation policies: multi-step, delays, repeat, ack stops escalation
- [x] Alert ingestion: generic webhook + Prometheus Alertmanager
- [x] Fingerprinting + 10-minute deduplication
- [x] Notification delivery: log channel + SMTP email
- [x] Incident lifecycle: trigger / acknowledge / resolve (+ auto-resolve)
- [x] Audit log (append-only)
- [x] Postgres schema + migrations, memory store for dev/tests
- [x] Docker Compose deployment
- [x] Static operations page (incidents, services, on-call now)
- [x] ADRs, threat model, API docs

## Milestone 2 — Observability integrations (next)

- [ ] Datadog, Grafana, Splunk, New Relic, Elastic, CloudWatch, Azure
      Monitor webhook parsers (same IngestRequest pipeline)
- [ ] Kubernetes events receiver
- [ ] SMS/voice via Twilio; Slack notifications
- [x] Alert correlation, suppression, severity classification, storm detection
      (v0.2.0: deterministic storm detection, ≥5 firing alerts / service /
      10 min; correlation + suppression still open)
- [x] Command center: static dark ops console at `/` (v0.2.0 — live
      incidents with ticking time-to-ack, incident timeline, storm banner,
      escalation simulator). The full Next.js console (12 screens) is
      still open.
- [ ] NATS JetStream event backbone (alert/escalation/audit subjects)
- [ ] OpenTelemetry instrumentation, Prometheus metrics, Grafana dashboards
- [ ] Incident simulations harness (CrashLoopBackOff, DB exhaustion, DNS
      failure, bad deploy, expired TLS, cascading failure) with measured
      baselines — the MTTR yardstick M3 is judged against

## Milestone 3 — AI investigation

- [ ] Provider-agnostic agent runtime: OpenAI, Anthropic, Gemini,
      Ollama, vLLM behind the `ai.Provider` interface
- [ ] Incident commander + specialist agents (triage, investigation,
      Kubernetes, cloud, database, network, knowledge, communication)
- [ ] Evidence-grounded hypotheses (source, timestamp, resource,
      confidence) — never bare assertions
- [ ] Historical incident retrieval (pgvector) for the knowledge agent
- [ ] Deterministic evaluation: agent time-to-root-cause vs human-only
      baseline on the M2 simulation suite; publish the numbers

## Milestone 4 — Autonomous operations

- [ ] Runbook execution via Temporal (durable, resumable)
- [ ] Approval workflows for remediation; dry-run mode; blast-radius
      assessment; idempotency; rollback procedures
- [ ] Controlled remediation: pod restart, deployment rollback/scale,
      cache clear, credential rotation (all policy-gated, audited)
- [ ] Postmortem agent: draft postmortems from the incident timeline

## Milestone 5 — Enterprise readiness

- [ ] Multi-tenancy
- [ ] SSO: OIDC + SAML
- [ ] RBAC fine-grained permissions
- [ ] High-availability deployment (multi-instance, Helm chart)
- [ ] Terraform examples
- [ ] Secrets management integration, encryption at rest, data retention
