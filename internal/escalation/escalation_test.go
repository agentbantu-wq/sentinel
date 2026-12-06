package escalation

import (
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

func mustTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func testPolicy() *model.EscalationPolicy {
	return &model.EscalationPolicy{
		ID:   "pol-1",
		Name: "Default",
		Steps: []model.EscalationStep{
			{DelayMinutes: 0, Targets: []model.Target{{Type: model.TargetSchedule, ID: "sched-1"}}},
			{DelayMinutes: 5, Targets: []model.Target{{Type: model.TargetUser, ID: "manager"}}},
			{DelayMinutes: 15, Targets: []model.Target{{Type: model.TargetTeam, ID: "team-1"}}},
		},
	}
}

func testIncident() *model.Incident {
	now := mustTime("2026-12-06T12:00:00Z")
	return &model.Incident{
		ID:               "inc-1",
		Status:           model.IncidentTriggered,
		EscalationStep:   0,
		NextEscalationAt: &now,
		CreatedAt:        now,
	}
}

func TestStepZeroDueImmediately(t *testing.T) {
	pol := testPolicy()
	inc := testIncident()
	plan := Next(pol, inc, mustTime("2026-12-06T12:00:00Z"))
	if !plan.Due || plan.Step != 0 {
		t.Fatalf("expected step 0 due, got %+v", plan)
	}
	if plan.NextAt == nil || !plan.NextAt.Equal(mustTime("2026-12-06T12:05:00Z")) {
		t.Errorf("next step due = %v, want 12:05", plan.NextAt)
	}
}

func TestStepOneWaitsForDelay(t *testing.T) {
	pol := testPolicy()
	inc := testIncident()
	// Step 0 fired at 12:00; step 1 is due at 12:05.
	inc.EscalationStep = 1
	next := mustTime("2026-12-06T12:05:00Z")
	inc.NextEscalationAt = &next
	if plan := Next(pol, inc, mustTime("2026-12-06T12:03:00Z")); plan.Due {
		t.Errorf("step 1 due early: %+v", plan)
	}
	if plan := Next(pol, inc, mustTime("2026-12-06T12:05:00Z")); !plan.Due || plan.Step != 1 {
		t.Errorf("step 1 not due at 12:05: %+v", plan)
	}
}

func TestAcknowledgedNeverEscalates(t *testing.T) {
	pol := testPolicy()
	inc := testIncident()
	inc.Status = model.IncidentAcknowledged
	if plan := Next(pol, inc, mustTime("2026-12-06T12:00:00Z")); plan.Due {
		t.Errorf("acknowledged incident escalated: %+v", plan)
	}
	inc.Status = model.IncidentResolved
	if plan := Next(pol, inc, mustTime("2026-12-06T12:00:00Z")); plan.Due {
		t.Errorf("resolved incident escalated: %+v", plan)
	}
}

func TestAdvanceThroughPolicy(t *testing.T) {
	pol := testPolicy()
	inc := testIncident()
	fired := mustTime("2026-12-06T12:00:00Z")
	nextStep, nextAt, done := Advance(pol, inc, 0, fired)
	if done || nextStep != 1 || nextAt == nil || !nextAt.Equal(mustTime("2026-12-06T12:05:00Z")) {
		t.Errorf("advance from step 0: step=%d at=%v done=%v", nextStep, nextAt, done)
	}
	nextStep, nextAt, done = Advance(pol, inc, 1, mustTime("2026-12-06T12:05:00Z"))
	if done || nextStep != 2 || nextAt == nil || !nextAt.Equal(mustTime("2026-12-06T12:20:00Z")) {
		t.Errorf("advance from step 1: step=%d at=%v done=%v", nextStep, nextAt, done)
	}
	_, _, done = Advance(pol, inc, 2, mustTime("2026-12-06T12:20:00Z"))
	if !done {
		t.Errorf("advance from last step should be done")
	}
}

func TestRepeatRunsPolicyAgain(t *testing.T) {
	pol := testPolicy()
	pol.Repeat = 1
	inc := testIncident()
	// First run completed.
	inc.EscalationStep = 3
	inc.EscalationsRun = 1
	plan := Next(pol, inc, mustTime("2026-12-06T13:00:00Z"))
	if !plan.Due || plan.Step != 0 {
		t.Fatalf("expected repeat run step 0 due, got %+v", plan)
	}
	// After the repeat run also completes, no more escalation.
	inc.EscalationsRun = 2
	if plan := Next(pol, inc, mustTime("2026-12-06T13:00:00Z")); plan.Due {
		t.Errorf("policy repeated past Repeat=1: %+v", plan)
	}
}

func TestNoRepeatStopsAtEnd(t *testing.T) {
	pol := testPolicy()
	inc := testIncident()
	inc.EscalationStep = 3
	inc.EscalationsRun = 1
	if plan := Next(pol, inc, mustTime("2026-12-06T13:00:00Z")); plan.Due {
		t.Errorf("exhausted policy with Repeat=0 escalated: %+v", plan)
	}
}

func TestTargetsFor(t *testing.T) {
	pol := testPolicy()
	if tg := TargetsFor(pol, 1); len(tg) != 1 || tg[0].ID != "manager" {
		t.Errorf("step 1 targets = %+v", tg)
	}
	if tg := TargetsFor(pol, 99); tg != nil {
		t.Errorf("invalid step targets = %+v", tg)
	}
}
