package storm

import (
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

func mkAlert(t *testing.T, svc, fp, sev string, created, last time.Time) *model.Alert {
	t.Helper()
	return &model.Alert{
		ServiceID: svc, Fingerprint: fp, Severity: sev,
		Status: "firing", CreatedAt: created, LastSeenAt: last,
	}
}

func TestDetectThreshold(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)
	// 4 firing alerts: below threshold, no storm.
	alerts := []*model.Alert{}
	for i := 0; i < 4; i++ {
		alerts = append(alerts, mkAlert(t, "svc-a", "fp"+string(rune('a'+i)), model.SeverityWarning, now.Add(-2*time.Minute), now.Add(-time.Minute)))
	}
	if got := Detect(alerts, now); len(got) != 0 {
		t.Fatalf("4 alerts: storms = %d, want 0", len(got))
	}
	// 5th alert tips it over.
	alerts = append(alerts, mkAlert(t, "svc-a", "fp-e", model.SeverityCritical, now.Add(-time.Minute), now))
	got := Detect(alerts, now)
	if len(got) != 1 {
		t.Fatalf("5 alerts: storms = %d, want 1", len(got))
	}
	s := got[0]
	if s.ServiceID != "svc-a" || s.AlertCount != 5 || s.DistinctFingerprints != 5 {
		t.Fatalf("storm = %+v, want svc-a/5/5", s)
	}
	if s.MaxSeverity != model.SeverityCritical {
		t.Fatalf("max severity = %q, want critical", s.MaxSeverity)
	}
}

func TestDetectWindowAndStatus(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)
	alerts := []*model.Alert{}
	// 4 fresh + 1 stale (outside the 10-minute window) + 1 resolved.
	for i := 0; i < 4; i++ {
		alerts = append(alerts, mkAlert(t, "svc-a", "fp"+string(rune('a'+i)), model.SeverityWarning, now.Add(-2*time.Minute), now.Add(-time.Minute)))
	}
	alerts = append(alerts, mkAlert(t, "svc-a", "fp-old", model.SeverityCritical, now.Add(-30*time.Minute), now.Add(-11*time.Minute)))
	resolved := mkAlert(t, "svc-a", "fp-res", model.SeverityCritical, now.Add(-time.Minute), now)
	resolved.Status = "resolved"
	alerts = append(alerts, resolved)
	if got := Detect(alerts, now); len(got) != 0 {
		t.Fatalf("4 fresh + stale + resolved: storms = %d, want 0", len(got))
	}
}

func TestDetectGroupsByService(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 30, 0, 0, time.UTC)
	alerts := []*model.Alert{}
	for i := 0; i < 6; i++ {
		alerts = append(alerts, mkAlert(t, "svc-a", "fp-a"+string(rune('a'+i)), model.SeverityWarning, now.Add(-time.Minute), now))
	}
	for i := 0; i < 5; i++ {
		alerts = append(alerts, mkAlert(t, "svc-b", "fp-b"+string(rune('a'+i)), model.SeverityInfo, now.Add(-time.Minute), now))
	}
	got := Detect(alerts, now)
	if len(got) != 2 {
		t.Fatalf("storms = %d, want 2", len(got))
	}
	if got[0].ServiceID != "svc-a" || got[0].AlertCount != 6 {
		t.Fatalf("first storm = %+v, want svc-a/6", got[0])
	}
	// Same fingerprint counted once in DistinctFingerprints.
	alerts2 := []*model.Alert{}
	for i := 0; i < 5; i++ {
		alerts2 = append(alerts2, mkAlert(t, "svc-c", "same-fp", model.SeverityWarning, now.Add(-time.Minute), now))
	}
	got2 := Detect(alerts2, now)
	if len(got2) != 1 || got2[0].DistinctFingerprints != 1 || got2[0].AlertCount != 5 {
		t.Fatalf("same-fingerprint storm = %+v, want count 5 / distinct 1", got2)
	}
}
