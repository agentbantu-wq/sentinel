// Package ai is the provider-agnostic agent runtime — the seam where
// Sentinel becomes AI-native in Milestone 3.
//
// M1 status: interfaces and types only. The runtime ships with
// NoopProvider, which makes every AI call fail closed with "AI disabled":
// the core paging path never depends on a model, and no AI code runs
// unless an operator explicitly configures a provider. Nothing in this
// package is invoked by the paging, escalation or notification paths
// (see ADR-0002 and ADR-0004).
//
// Design commitments carried into M3:
//   - Providers are interchangeable infrastructure (OpenAI, Anthropic,
//     Gemini, Ollama, vLLM) behind one interface.
//   - Agents are narrowly scoped, tool-bound, and read-only by default.
//   - Every hypothesis carries evidence: source, timestamp, resource,
//     confidence, and the steps that produced it. A finding without
//     evidence is not a finding.
//   - Agents never fabricate observations; a tool that returns nothing
//     is reported as no data, never invented.
package ai

import (
	"context"
	"errors"
	"time"
)

// ErrDisabled is returned when no AI provider is configured.
var ErrDisabled = errors.New("ai provider not configured (set SENTINEL_AI_PROVIDER)")

// Message is one turn of a model conversation.
type Message struct {
	Role    string `json:"role"` // "system", "user", "assistant", "tool"
	Content string `json:"content"`
}

// CompletionRequest is a single model call.
type CompletionRequest struct {
	System     string    `json:"system"`
	Messages   []Message `json:"messages"`
	MaxTokens  int       `json:"max_tokens"`
	Temperature float64  `json:"temperature"`
	// JSONMode asks the provider for a structured JSON response.
	JSONMode bool `json:"json_mode"`
	// BudgetCents caps the cost of this call; providers that cannot
	// enforce it must return an error rather than overspend.
	BudgetCents int `json:"budget_cents"`
}

// CompletionResponse is a single model answer with usage accounting.
type CompletionResponse struct {
	Content      string `json:"content"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	CostCents    int    `json:"cost_cents"`
	Model        string `json:"model"`
}

// Provider is one model backend. Implementations exist per vendor in M3;
// the interface is deliberately small so a local Ollama model and a
// hosted frontier model are interchangeable.
type Provider interface {
	Name() string
	Complete(ctx context.Context, req CompletionRequest) (CompletionResponse, error)
}

// NoopProvider is the M1 default: every call fails closed.
type NoopProvider struct{}

func (NoopProvider) Name() string { return "none" }

func (NoopProvider) Complete(context.Context, CompletionRequest) (CompletionResponse, error) {
	return CompletionResponse{}, ErrDisabled
}

// Evidence is one grounded observation. An agent finding is a list of
// Evidence plus a confidence score — never a bare assertion.
type Evidence struct {
	Source     string    `json:"source"`     // e.g. "prometheus:cpu_usage", "k8s:pod/checkout-7d9"
	Timestamp  time.Time `json:"timestamp"`
	Resource   string    `json:"resource"`
	Detail     string    `json:"detail"`
	Confidence float64   `json:"confidence"` // 0.0–1.0
}

// Hypothesis is a ranked possible root cause.
type Hypothesis struct {
	Rank       int        `json:"rank"`
	Summary    string     `json:"summary"`
	Confidence float64    `json:"confidence"`
	Evidence   []Evidence `json:"evidence"`
	NextSteps  []string   `json:"next_steps"`
}

// Investigation is the output of one autonomous investigation run.
type Investigation struct {
	IncidentID string       `json:"incident_id"`
	StartedAt  time.Time    `json:"started_at"`
	FinishedAt *time.Time   `json:"finished_at,omitempty"`
	Hypotheses []Hypothesis `json:"hypotheses"`
	// ActionsProposed lists remediations the agents suggest. Nothing
	// here executes without human approval (see ADR-0002).
	ActionsProposed []string `json:"actions_proposed"`
	// CostCents is the total model spend for this investigation.
	CostCents int `json:"cost_cents"`
}

// Runtime orchestrates agents for one incident. M1 ships only the
// disabled runtime; the M3 implementation (commander + specialist
// agents) plugs into this interface.
type Runtime interface {
	// Investigate runs the autonomous investigation for an incident.
	// With NoopProvider it returns ErrDisabled immediately.
	Investigate(ctx context.Context, incidentID string) (*Investigation, error)
}

// DisabledRuntime is the M1 runtime: it always declines.
type DisabledRuntime struct {
	provider Provider
}

// NewDisabledRuntime builds the M1 runtime around the given provider
// (normally NoopProvider).
func NewDisabledRuntime(p Provider) *DisabledRuntime {
	if p == nil {
		p = NoopProvider{}
	}
	return &DisabledRuntime{provider: p}
}

func (r *DisabledRuntime) Investigate(context.Context, string) (*Investigation, error) {
	return nil, ErrDisabled
}
