# Sentinel

**AI-native on-call and incident response — GoAlert rebuilt from first
principles for an agentic world.**

Sentinel's mission: reduce the time between detecting an incident and
restoring service by giving every engineering team an intelligent,
autonomous incident response system.

> **Status: v0.2.0 — deterministic paging plus the command center (QA'd
> 2026-12-06, see [docs/QA-REPORT-2026-12-06.md](docs/QA-REPORT-2026-12-06.md)).
> AI investigation is Milestone 3 and is not in this release.**
> The server runs with zero AI configured, and paging works fully without
> it. That is a design guarantee, not a limitation — see
> [ADR-0002](docs/adr/0002-deterministic-paging.md).

## What Sentinel does today (v0.2.0)

- **On-call schedules** — weekly/daily/hourly rotations, overrides,
  timezones, next-handoff computation.
- **Escalation policies** — multi-step, time-driven escalation with
  repeat; acknowledgement stops all further paging.
- **Escalation simulator** — dry-run any policy at any time ("what
  happens if this fires at 3am?") with the exact page sequence and
  on-call names; writes nothing, pages nobody.
- **Alert ingestion** — generic webhook + Prometheus Alertmanager
  receiver, with fingerprinting and 10-minute deduplication (alert
  storms collapse into one incident). The Alertmanager receiver accepts
  full real-world payloads, including `fingerprint`/`generatorURL`.
- **Alert storm detection** — deterministic: ≥5 firing alerts from one
  service in 10 minutes raises a storm banner in the command center.
- **Incident lifecycle** — triggered → acknowledged → resolved, with
  time-to-ack / time-to-resolve tracking and auto-resolve from
  Alertmanager. Every incident has a timeline (audit + notifications,
  oldest first).
- **Command center** — dark ops console at `/`: live incident list with
  ticking time-to-ack, incident detail with timeline and next-escalation
  preview, storm banner, escalation simulator, on-call now. No build
  step; the full Next.js console is still Milestone 2.
- **Notifications** — log channel always on; real SMTP email when
  configured. SMS/voice/Slack arrive in Milestone 2.
- **Audit log** — every lifecycle and configuration change, append-only.
- **Auth** — bcrypt passwords (minimum 8 characters), bearer session
  tokens, admin bootstrap.
- **Deployment** — single Go binary + PostgreSQL, or `docker compose up`.

## What Sentinel does NOT do yet (honest roadmap)

- No AI investigation, no agents, no autonomous remediation — Milestone 3/4.
  `POST /api/v1/ai/investigate/{id}` returns 503 with that explanation.
- No SMS/voice/Slack notifications yet — Milestone 2.
- No SSO/OIDC, no multi-tenancy — Milestone 5.
- No Next.js frontend yet — v0.2.0 ships a static command center at `/`.
  The full 12-screen console is Milestone 2.
- No production users are claimed. This is a v0.2.0 built and tested by
  its author; it is early, evaluation-stage software, and no production
  deployment is claimed. If you try it, the feedback section below is
  the fastest way to shape what gets built next.

## Quick start

```bash
# Fastest: in-memory store, log notifier, random admin password printed once.
go run ./cmd/sentinel

# Or with Docker Compose (PostgreSQL store):
docker compose up -d
```

Open http://localhost:8080, sign in with the bootstrap admin credentials
from the server log, then create a schedule, a policy and a service.
The service's integration key is shown in the API response — keep it
secret; it is the only credential that can file alerts for that service.

Fire a test alert:

```bash
curl -X POST http://localhost:8080/api/v1/ingest/generic \
  -H "X-Sentinel-Key: <integration-key>" \
  -H "Content-Type: application/json" \
  -d @examples/sample-alerts/generic-webhook.json
```

See [docs/api.md](docs/api.md) for the full API and
[docs/milestone-1-plan.md](docs/milestone-1-plan.md) for what was built
and how it was verified.

## Evaluate it in 10 minutes

No account, no AI provider, and no database are needed for a first look
(the in-memory quick start above is enough):

1. Start the server and sign in with the bootstrap admin credentials
   printed in the log.
2. Create a schedule, an escalation policy, and a service.
3. Run the escalation simulator for a 3am fire time and check the exact
   page sequence and on-call names it previews — it writes nothing and
   pages nobody.
4. Fire the sample generic-webhook alert above and watch the incident
   appear in the command center with its timeline and
   next-escalation preview.
5. Acknowledge, then resolve, the incident and confirm escalation stops
   and the audit log records each step.

If any step does not behave as described here, that is a bug worth
reporting — see below.

## Feedback wanted

Sentinel is early and the roadmap is driven by what evaluators actually
hit. The most useful reports are concrete: what you tried, what you
expected, and what happened instead.

- **Bugs and feature requests:** open an issue — templates are provided
  for both.
- **Questions and design discussion:** use GitHub Discussions,
  especially before proposing changes to the paging path (read ADR-0002
  first).
- **Trying it at work:** a short note on your setup (team size, current
  paging tool, what is missing) is the single most valuable signal for
  prioritising Milestone 2 integrations.

## Architecture in one paragraph

A modular monolith in Go: `internal/model` (domain types),
`internal/store` (persistence boundary: memory + Postgres),
`internal/schedule` (who is on call — pure time math),
`internal/escalation` (who gets paged next — pure policy math),
`internal/alert` (normalize/fingerprint/dedupe),
`internal/service` (orchestration), `internal/notify` (channels),
`internal/ai` (provider-agnostic runtime — interfaces only in M1),
`internal/httpapi` (REST + UI), `internal/worker` (escalation ticker).
Full detail: [ARCHITECTURE.md](ARCHITECTURE.md).

## The three decisions that matter

1. **Deterministic paging, probabilistic reasoning.** An LLM never
   decides whether a critical page is delivered. Scheduling, escalation
   and notification work with zero AI and zero network calls to model
   providers. AI proposes; the deterministic core disposes.
2. **Evidence before agents.** Reliable integrations (Datadog, Splunk,
   Kubernetes, cloud APIs) come before autonomous agents. An agent
   that cannot observe cannot investigate.
3. **Prove reduced MTTR.** Every AI capability ships with a measured
   baseline: time-to-root-cause vs a human-only run on the same
   incident scenarios (see `docs/` simulations in Milestone 3).

## Project layout

```
cmd/sentinel            server entrypoint
internal/model          domain types
internal/store          Store interface, memory + Postgres implementations
internal/schedule       on-call math (rotations, overrides, handoffs)
internal/escalation     paging engine (steps, delays, repeats)
internal/alert          ingestion, fingerprinting, dedup, parsers
internal/incident       lifecycle state machine
internal/service        orchestration (ingest -> page -> ack -> resolve)
internal/notify         notification channels
internal/ai             provider-agnostic agent runtime (M3; disabled in M1)
internal/httpapi        REST API + static UI
internal/worker         escalation ticker
internal/store/migrations  Postgres schema (auto-applied)
web/                    static operations page
examples/sample-alerts  realistic webhook fixtures
docs/adr/               architecture decision records
```

## Development

```bash
make test    # unit + end-to-end tests
make e2e     # the HTTP golden path only
make vet     # go vet
make build   # builds ./sentinel
make run     # build + run with memory store
```

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Please read the ADRs first —
especially ADR-0002 — before proposing changes to the paging path.

## License

Apache License 2.0. See [LICENSE](LICENSE).

## Citation

If you use sentinel in your work, please cite it using the metadata in [CITATION.cff](CITATION.cff) — GitHub's "Cite this repository" button uses the same file. Author: Shiva Sampathi.

## Related tools

Part of a small set of deterministic, local-first reliability tools by the same author:

- [alertnoise](https://github.com/agentbantu-wq/alertnoise) — audit alert history for noisy, flapping, non-actionable pages
- [postmortem-copilot](https://github.com/agentbantu-wq/postmortem-copilot) — turn incident timelines into blameless postmortem drafts, with a deterministic eval gate
- [k8s-timeline](https://github.com/agentbantu-wq/k8s-timeline) — reconstruct a Kubernetes incident timeline from cluster state
