// Package escalation is the deterministic paging engine.
//
// Given an incident and its service's escalation policy, it answers: who
// should be notified now, and when is the next step due? It is pure
// time/policy math — no I/O, no AI, no randomness — so the whole paging
// contract can be tested exhaustively. See ADR-0002: an LLM must never
// decide whether a critical page is delivered, and this package is why
// that guarantee holds: the escalation path does not import the ai package
// at all.
package escalation

import (
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// Plan describes the next escalation action for an incident at time now.
// Due is true when a step should fire now. Step is the policy step index
// that fires; NextAt is when the following step becomes due (nil when the
// policy is exhausted and will not repeat).
type Plan struct {
	Due    bool
	Step   int
	NextAt *time.Time
}

// Next computes the escalation plan for an incident at time now.
//
// Semantics:
//   - Acknowledged or resolved incidents never escalate.
//   - Step 0 fires immediately at incident creation (DelayMinutes 0).
//   - Each later step fires DelayMinutes after the previous step fired.
//   - After the last step, the policy repeats Repeat more times
//     (Repeat 0 = run once). EscalationsRun counts completed runs.
//   - The incident's EscalationStep/NextEscalationAt fields are the
//     durable cursor; Next() is pure and derives the plan from them.
func Next(policy *model.EscalationPolicy, inc *model.Incident, now time.Time) Plan {
	if inc.Status != model.IncidentTriggered {
		return Plan{}
	}
	if len(policy.Steps) == 0 {
		return Plan{}
	}
	if inc.EscalationStep >= len(policy.Steps) {
		// Policy exhausted. Repeat if runs remain.
		if policy.Repeat > 0 && inc.EscalationsRun <= policy.Repeat {
			// Start a new run at the first step, due now (the last
			// step's time has passed — we are past the end).
			_, nextAt, _ := Advance(policy, inc, 0, now)
			return Plan{Due: true, Step: 0, NextAt: nextAt}
		}
		return Plan{}
	}
	if inc.NextEscalationAt == nil {
		// Not yet scheduled (should not happen in production: the
		// service layer always sets it). Treat step as due now.
		_, nextAt, _ := Advance(policy, inc, inc.EscalationStep, now)
		return Plan{Due: true, Step: inc.EscalationStep, NextAt: nextAt}
	}
	if now.Before(*inc.NextEscalationAt) {
		return Plan{Due: false, Step: inc.EscalationStep, NextAt: inc.NextEscalationAt}
	}
	_, nextAt, _ := Advance(policy, inc, inc.EscalationStep, now)
	return Plan{Due: true, Step: inc.EscalationStep, NextAt: nextAt}
}

// Advance returns the incident's next cursor after step stepIdx fires at
// time firedAt: the following step index and when it is due. When the
// policy is exhausted it reports done=true and the caller decides about
// repeats (see Next).
func Advance(policy *model.EscalationPolicy, inc *model.Incident, stepIdx int, firedAt time.Time) (nextStep int, nextAt *time.Time, done bool) {
	nextStep = stepIdx + 1
	if nextStep >= len(policy.Steps) {
		return nextStep, nil, true
	}
	delay := time.Duration(policy.Steps[nextStep].DelayMinutes) * time.Minute
	at := firedAt.Add(delay)
	return nextStep, &at, false
}

// FirstDue computes when step 0 of a policy is due for a newly created
// incident: immediately (step 0 has DelayMinutes 0 by convention, but a
// policy may deliberately delay the first page).
func FirstDue(policy *model.EscalationPolicy, createdAt time.Time) *time.Time {
	return stepDue(policy, 0, createdAt)
}

func stepDue(policy *model.EscalationPolicy, stepIdx int, from time.Time) *time.Time {
	if stepIdx < 0 || stepIdx >= len(policy.Steps) {
		return nil
	}
	delay := time.Duration(policy.Steps[stepIdx].DelayMinutes) * time.Minute
	at := from.Add(delay)
	return &at
}

// TargetsFor returns the targets of a policy step, or nil for an invalid index.
func TargetsFor(policy *model.EscalationPolicy, stepIdx int) []model.Target {
	if stepIdx < 0 || stepIdx >= len(policy.Steps) {
		return nil
	}
	return policy.Steps[stepIdx].Targets
}
