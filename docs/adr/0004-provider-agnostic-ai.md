# ADR-0004: Provider-agnostic AI runtime

- **Status:** Accepted (2026-12-06) — interfaces only in M1;
  implementations land in Milestone 3.
- **Context:** Models are interchangeable infrastructure, not product
  identity. Tying Sentinel to one vendor would make the project hostage
  to that vendor's pricing, availability and policy changes — and would
  exclude self-hosted teams entirely.
- **Decision:** All model access goes through the `ai.Provider`
  interface (`Complete(ctx, CompletionRequest) (CompletionResponse, error)`):
  - Providers: OpenAI, Anthropic, Gemini, Ollama, vLLM — one
    implementation each in M3, all behind the same interface.
  - Requests carry a cost budget (`BudgetCents`); a provider that
    cannot enforce it must error rather than overspend.
  - Structured (JSON) output mode is the default for agent work, so
    hypotheses are parseable and validatable.
  - Embeddings are a separate, swappable interface; pgvector is the
    initial vector store.
  - Local/self-hosted models are first-class: core functionality must
    never require a proprietary provider (see the product vision).
- **Agent rules (carried into M3):**
  - Narrow scope per agent; explicit, typed, permission-controlled tools.
  - Read-only investigation by default; remediation needs approval.
  - Every hypothesis carries evidence (source, timestamp, resource,
    confidence, steps). A finding without evidence is not a finding.
  - Agents never fabricate observations; empty tool results are
    reported as no data.
  - Every agent action is observable and interruptible; every workflow
    resumable after failure.
- **Consequences:**
  - Positive: vendor independence; local models work; cost is bounded
    and visible per investigation.
  - Positive: evaluation is provider-independent — the same incident
    scenarios run against every provider, and the numbers are
    comparable.
  - Negative: the interface is the lowest common denominator; exotic
    vendor features (native tool use, reasoning modes) need adapters.
  - Negative: more code to maintain per provider. Accepted: the
    alternative (one vendor) is a strategic risk.
- **Status in M1:** `internal/ai` contains the interfaces, the
  `NoopProvider` (every call fails closed with "AI disabled"), and the
  `DisabledRuntime`. Nothing in the paging path imports this package.
