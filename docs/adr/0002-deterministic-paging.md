# ADR-0002: Deterministic paging, probabilistic reasoning

- **Status:** Accepted (2026-12-06) — the most important decision in
  this repository. It is not negotiable without a new ADR.
- **Context:** The product vision is AI-native: agents investigate,
  hypothesize and propose remediation. The temptation is to let the AI
  decide who gets paged, when, and about what.
- **Decision:** The paging path — scheduling, escalation, notification
  delivery — is fully deterministic and contains no AI:
  - `internal/schedule` and `internal/escalation` are pure functions
    of time and policy. They import no AI code, make no network calls,
    and cannot fail for reasons other than bad configuration or a
    dead database.
  - The first page fires synchronously at ingestion (step 0), not on a
    worker tick and not after any model call.
  - The AI runtime (`internal/ai`) is interfaces-only in M1 and its
    endpoint returns 503. When M3 ships it, the runtime may *read*
    incidents and *propose* actions, but it may never page, escalate,
    acknowledge or resolve anything, and it may never suppress a page.
  - If every LLM provider is down, paging is unaffected. This is
    tested implicitly: the entire test suite runs with the AI runtime
    disabled.
- **Consequences:**
  - Positive: paging reliability is bounded by Postgres + the binary,
    not by model availability, token budgets or prompt quality.
  - Positive: the escalation contract is exhaustively testable
    (table-driven tests over time/policy).
  - Negative: AI cannot "smartly" skip pages. That is intentional:
    skipping a page is a safety decision, and safety decisions belong
    to humans and deterministic policy (suppression rules are explicit
    configuration, Milestone 2 — never model output).
- **Rule for contributors:** any change that lets model output
  influence whether, when, or to whom a page is delivered requires a
  new ADR and explicit maintainer approval. The default answer is no.
