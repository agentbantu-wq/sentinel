package service

import (
	"context"
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/alert"
	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/notify"
	"github.com/agentbantu-wq/sentinel/internal/store"
)

// recordingNotifier captures pages for assertions.
type recordingNotifier struct {
	sent []string // "userID:incidentID"
}

func (r *recordingNotifier) Channel() string { return model.ChannelLog }
func (r *recordingNotifier) Send(_ context.Context, n *model.Notification, u *model.User, _ *model.Incident) error {
	r.sent = append(r.sent, u.ID+":"+n.IncidentID)
	return nil
}

type fixture struct {
	svc   *Service
	st    *store.MemoryStore
	rec   *recordingNotifier
	alice *model.User
	bob   *model.User
	svcID string
	polID string
}

func setupFixture(t *testing.T) *fixture {
	t.Helper()
	st := store.NewMemoryStore()
	rec := &recordingNotifier{}
	d := notify.NewDispatcher(st, rec)
	svc := New(st, d)
	ctx := context.Background()
	now := time.Now().UTC()

	alice := &model.User{Name: "Alice", Email: "alice@example.com", Role: "user", CreatedAt: now}
	bob := &model.User{Name: "Bob", Email: "bob@example.com", Role: "user", CreatedAt: now}
	for _, u := range []*model.User{alice, bob} {
		if err := st.CreateUser(ctx, u); err != nil {
			t.Fatalf("create user: %v", err)
		}
	}
	sched := &model.Schedule{
		Name: "Primary", Timezone: "UTC",
		Rotations: []model.Rotation{{
			Name: "weekly", Type: model.RotationWeekly,
			Participants: []string{alice.ID, bob.ID},
			Start:        now.Add(-24 * time.Hour), ShiftHours: 168,
		}},
		CreatedAt: now,
	}
	if err := st.CreateSchedule(ctx, sched); err != nil {
		t.Fatalf("create schedule: %v", err)
	}
	pol := &model.EscalationPolicy{
		Name: "Default",
		Steps: []model.EscalationStep{
			{DelayMinutes: 0, Targets: []model.Target{{Type: model.TargetSchedule, ID: sched.ID}}},
			{DelayMinutes: 5, Targets: []model.Target{{Type: model.TargetUser, ID: bob.ID}}},
		},
		CreatedAt: now,
	}
	if err := st.CreatePolicy(ctx, pol); err != nil {
		t.Fatalf("create policy: %v", err)
	}
	s := &model.Service{Name: "checkout", EscalationPolicyID: pol.ID, CreatedAt: now}
	if err := st.CreateService(ctx, s); err != nil {
		t.Fatalf("create service: %v", err)
	}
	return &fixture{svc: svc, st: st, rec: rec, alice: alice, bob: bob, svcID: s.ID, polID: pol.ID}
}

func TestIngestCreatesIncidentAndPagesOnCall(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	res, err := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical,
		Source: "synthetic-test", Labels: map[string]string{"job": "checkout"},
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if res.Deduplicated || res.IncidentID == "" {
		t.Fatalf("unexpected ingest result: %+v", res)
	}
	inc, err := f.st.GetIncident(ctx, res.IncidentID)
	if err != nil {
		t.Fatalf("get incident: %v", err)
	}
	if inc.Status != model.IncidentTriggered {
		t.Errorf("incident status = %q, want triggered", inc.Status)
	}
	// Step 0 fires synchronously: Alice is on call (rotation started
	// yesterday, weekly shift, Alice first).
	if len(f.rec.sent) != 1 {
		t.Fatalf("pages sent = %d, want 1: %v", len(f.rec.sent), f.rec.sent)
	}
	if got := f.rec.sent[0]; got != f.alice.ID+":"+inc.ID {
		t.Errorf("page = %q, want alice paged for %s", got, inc.ID)
	}
	notes, _ := f.st.ListNotifications(ctx, inc.ID)
	if len(notes) != 1 || notes[0].Status != "sent" {
		t.Errorf("notifications = %+v, want 1 sent", notes)
	}
}

func TestIngestDeduplicatesWithinWindow(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	req := alert.IngestRequest{Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{"job": "checkout"}}
	res1, err := f.svc.Ingest(ctx, f.svcID, req)
	if err != nil {
		t.Fatalf("first ingest: %v", err)
	}
	res2, err := f.svc.Ingest(ctx, f.svcID, req)
	if err != nil {
		t.Fatalf("second ingest: %v", err)
	}
	if !res2.Deduplicated || res2.IncidentID != res1.IncidentID {
		t.Errorf("second ingest should dedup into same incident: %+v", res2)
	}
	if len(f.rec.sent) != 1 {
		t.Errorf("pages sent = %d, want 1 (no re-page on dedup)", len(f.rec.sent))
	}
	inc, _ := f.st.GetIncident(ctx, res1.IncidentID)
	if inc.Occurrences != 2 {
		t.Errorf("occurrences = %d, want 2", inc.Occurrences)
	}
}

func TestEscalationFiresStepOneAfterAckDeadline(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	res, err := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{},
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	// Step 0 paged Alice. Move the clock 6 minutes forward so step 1
	// (5-minute delay, Bob) is due, then run the worker pass.
	inc, _ := f.st.GetIncident(ctx, res.IncidentID)
	future := inc.CreatedAt.Add(6 * time.Minute)
	f.svc.now = func() time.Time { return future }
	fired, err := f.svc.ProcessEscalations(ctx)
	if err != nil {
		t.Fatalf("process escalations: %v", err)
	}
	if fired != 1 {
		t.Fatalf("fired = %d, want 1", fired)
	}
	if len(f.rec.sent) != 2 {
		t.Fatalf("pages sent = %d, want 2: %v", len(f.rec.sent), f.rec.sent)
	}
	if got := f.rec.sent[1]; got != f.bob.ID+":"+inc.ID {
		t.Errorf("second page = %q, want bob paged", got)
	}
}

func TestAckStopsEscalation(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	res, err := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{},
	})
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	if _, err := f.svc.Acknowledge(ctx, res.IncidentID, f.alice.ID); err != nil {
		t.Fatalf("ack: %v", err)
	}
	future := time.Now().Add(30 * time.Minute)
	f.svc.now = func() time.Time { return future }
	fired, err := f.svc.ProcessEscalations(ctx)
	if err != nil {
		t.Fatalf("process escalations: %v", err)
	}
	if fired != 0 {
		t.Errorf("fired = %d after ack, want 0", fired)
	}
	if len(f.rec.sent) != 1 {
		t.Errorf("pages sent = %d, want 1 (ack stops escalation)", len(f.rec.sent))
	}
}

func TestResolveAndDoubleResolve(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	res, _ := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{},
	})
	if _, err := f.svc.Resolve(ctx, res.IncidentID, f.alice.ID); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if _, err := f.svc.Resolve(ctx, res.IncidentID, f.alice.ID); err == nil {
		t.Errorf("second resolve should fail")
	}
	// A repeat of the same alert after resolution opens a NEW incident.
	res2, err := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{},
	})
	if err != nil {
		t.Fatalf("re-ingest: %v", err)
	}
	if res2.Deduplicated || res2.IncidentID == res.IncidentID {
		t.Errorf("alert after resolve should open a new incident: %+v", res2)
	}
}

func TestAckOnResolvedIncidentFails(t *testing.T) {
	f := setupFixture(t)
	ctx := context.Background()
	res, _ := f.svc.Ingest(ctx, f.svcID, alert.IngestRequest{
		Title: "Checkout API down", Severity: model.SeverityCritical, Labels: map[string]string{},
	})
	_, _ = f.svc.Resolve(ctx, res.IncidentID, f.alice.ID)
	if _, err := f.svc.Acknowledge(ctx, res.IncidentID, f.alice.ID); err == nil {
		t.Errorf("ack on resolved incident should fail")
	}
}

func TestIngestUnknownServiceFails(t *testing.T) {
	f := setupFixture(t)
	_, err := f.svc.Ingest(context.Background(), "no-such-service", alert.IngestRequest{Title: "x"})
	if err == nil {
		t.Errorf("ingest to unknown service should fail")
	}
}
