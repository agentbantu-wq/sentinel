package incident

import (
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

func newIncident() *model.Incident {
	return &model.Incident{
		ID:        "inc-1",
		Status:    model.IncidentTriggered,
		CreatedAt: time.Now().UTC(),
	}
}

func TestAcknowledge(t *testing.T) {
	inc := newIncident()
	now := time.Now().UTC()
	if err := Acknowledge(inc, "alice", now); err != nil {
		t.Fatalf("ack: %v", err)
	}
	if inc.Status != model.IncidentAcknowledged || inc.AckedBy != "alice" || inc.AckedAt == nil {
		t.Errorf("after ack: %+v", inc)
	}
	if inc.NextEscalationAt != nil {
		t.Errorf("ack should clear next escalation")
	}
	if err := Acknowledge(inc, "alice", now); err == nil {
		t.Errorf("double ack should fail")
	}
}

func TestResolve(t *testing.T) {
	inc := newIncident()
	if err := Resolve(inc, "alice", time.Now().UTC()); err != nil {
		t.Fatalf("resolve from triggered: %v", err)
	}
	if inc.Status != model.IncidentResolved {
		t.Errorf("status = %q", inc.Status)
	}
	if err := Resolve(inc, "alice", time.Now().UTC()); err == nil {
		t.Errorf("double resolve should fail")
	}
	inc2 := newIncident()
	_ = Acknowledge(inc2, "alice", time.Now().UTC())
	if err := Resolve(inc2, "alice", time.Now().UTC()); err != nil {
		t.Fatalf("resolve from acknowledged: %v", err)
	}
}

func TestDurations(t *testing.T) {
	created := time.Now().UTC()
	inc := &model.Incident{Status: model.IncidentTriggered, CreatedAt: created}
	if d := TimeToAck(inc); d != 0 {
		t.Errorf("unacked TTA = %v", d)
	}
	acked := created.Add(90 * time.Second)
	inc.AckedAt = &acked
	if d := TimeToAck(inc); d != 90*time.Second {
		t.Errorf("TTA = %v, want 90s", d)
	}
}
