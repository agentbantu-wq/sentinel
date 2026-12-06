# Threat model (Milestone 1)

Scope: the M1 server (Go binary + PostgreSQL), its HTTP API, its
ingestion endpoints, and the static UI. Out of scope: AI agents (M3),
SSO (M5), the Next.js frontend (M2).

## Assets

| Asset | Value | Exposure |
|---|---|---|
| Paging reliability (the promise that a critical page is delivered) | Highest — a missed page is an outage that nobody responds to | Ingestion, escalation, notification paths |
| Integration keys | Alert injection for one service | `X-Sentinel-Key` header |
| Admin credentials / session tokens | Full configuration control | Login endpoint, bearer tokens |
| Incident data (titles, labels, summaries) | May contain service internals | API responses, logs |
| Audit log | Accountability for every action | API, database |

## Threats and mitigations (M1)

### T1 — Attacker files fake alerts (alert injection)
- **Vector:** guessed or leaked integration key; unauthenticated
  ingestion.
- **Impact:** false pages (alert fatigue, desensitization), or noise
  that masks a real incident.
- **Mitigations (done):** per-service random 256-bit keys; ingestion
  requires the key; keys are never returned in list responses in full
  (UI truncates); keys are not logged.
- **Gaps (M2):** no per-key rate limiting; no key rotation API;
  no IP allow-listing. A leaked key pages until the service is
  recreated.

### T2 — Credential theft / session hijacking
- **Vector:** stolen bearer token or admin password.
- **Impact:** full configuration control (change schedules, silence
  escalation, delete nothing — there is no delete path, but an attacker
  can acknowledge incidents to stop paging).
- **Mitigations (done):** bcrypt passwords; tokens are random 256-bit
  and stored hashed; 24h expiry; logout deletes the session.
- **Gaps (M2):** no rate limiting on login (brute force); no
  lockout; no MFA; tokens are bearer-only (stolen token = access
  until expiry). SSO/MFA is M5.

### T3 — Attacker acknowledges or resolves real incidents
- **Vector:** any authenticated session (including a compromised
  low-privilege user).
- **Impact:** paging stops; the incident is hidden.
- **Mitigations (done):** every ack/resolve is written to the
  append-only audit log with actor and timestamp; the UI shows who
  acked what.
- **Gaps (M2):** no per-incident authorization (any authenticated
  user can ack any incident); no alerting on ack-by-unusual-actor.
  Fine-grained RBAC is M5.

### T4 — Denial of service on the paging path
- **Vector:** alert flood (legitimate storm or malicious key use).
- **Impact:** worker/database saturation; delayed pages.
- **Mitigations (done):** fingerprint dedup collapses repeats into
  one incident (10-min window); step 0 pages synchronously, so the
  first page does not queue behind the flood.
- **Gaps (M2):** no ingestion rate limiting; no queue backpressure
  metrics; NATS (ADR-0003) will provide bounded queues and lag
  monitoring.

### T5 — Data exposure through logs / API
- **Vector:** alert titles/labels containing secrets (tokens in URLs,
  connection strings).
- **Impact:** secrets in logs, database, and API responses.
- **Mitigations (done):** passwords and session tokens are never
  logged; password hashes are stripped from API responses.
- **Gaps (M2):** no secret scrubbing on alert labels/titles;
  operators should configure monitoring to strip secrets before
  sending webhooks. Documented in SECURITY.md.

### T6 — Supply-chain / dependency compromise
- **Vector:** malicious Go module.
- **Impact:** code execution in the server.
- **Mitigations (done):** two dependencies only (lib/pq,
  golang.org/x/crypto), both pinned in go.sum; `go mod verify` in CI.
- **Gaps:** no automated dependency scanning yet (M2: govulncheck in CI).

### T7 — AI-specific threats (M3+, recorded now)
- Prompt injection via alert text (an alert title that instructs the
  agent); tool misuse; excessive agency (an agent taking a destructive
  remediation). Mitigations are specified in ADR-0004 (read-only by
  default, approval-gated remediation, evidence-required hypotheses)
  and will be tested with adversarial fixtures in M3.

## Trust boundaries

```
monitoring systems ──(integration key)──▶ ingestion ──▶ store
operators ──(bearer token)──▶ API ──▶ store
server ──(SMTP creds)──▶ mail server
server ──(DSN)──▶ PostgreSQL
```

The paging path trusts the database and the local clock. It does not
trust alert content (titles/labels are untrusted input — rendered
escaped in the UI, never executed).
