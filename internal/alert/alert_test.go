package alert

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

func TestFingerprintStable(t *testing.T) {
	a := Fingerprint("svc-1", "High CPU", map[string]string{"instance": "web-1", "job": "api"})
	b := Fingerprint("svc-1", "High CPU", map[string]string{"job": "api", "instance": "web-1"})
	if a != b {
		t.Errorf("fingerprint depends on label order: %s vs %s", a, b)
	}
	c := Fingerprint("svc-1", "high cpu", map[string]string{"instance": "web-1", "job": "api"})
	if a != c {
		t.Errorf("fingerprint should be case-insensitive on title")
	}
	d := Fingerprint("svc-2", "High CPU", map[string]string{"instance": "web-1", "job": "api"})
	if a == d {
		t.Errorf("fingerprint ignores service")
	}
	e := Fingerprint("svc-1", "High CPU", map[string]string{"instance": "web-2", "job": "api"})
	if a == e {
		t.Errorf("fingerprint ignores labels")
	}
}

func TestNormalizeSeverity(t *testing.T) {
	cases := map[string]string{
		"critical": "critical", "CRIT": "critical", "P1": "critical", "sev1": "critical",
		"warning": "warning", "": "warning", "P2": "warning", "major": "warning",
		"info": "info", "low": "info",
		"nonsense": "warning",
	}
	for in, want := range cases {
		if got := NormalizeSeverity(in); got != want {
			t.Errorf("NormalizeSeverity(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseGenericValidation(t *testing.T) {
	if _, err := ParseGeneric(GenericWebhook{Title: "  "}); err == nil {
		t.Errorf("empty title accepted")
	}
	req, err := ParseGeneric(GenericWebhook{Title: "DB down", Severity: "CRITICAL", Labels: map[string]string{"db": "primary"}})
	if err != nil {
		t.Fatalf("valid webhook rejected: %v", err)
	}
	if req.Severity != model.SeverityCritical {
		t.Errorf("severity = %q, want critical", req.Severity)
	}
	if req.Source == "" {
		t.Errorf("source default missing")
	}
}

func TestParseAlertmanager(t *testing.T) {
	raw := `{"receiver":"sentinel","status":"firing","alerts":[
		{"status":"firing","labels":{"alertname":"KubePodCrashLooping","severity":"critical","service":"checkout","pod":"checkout-7d9"},"annotations":{"summary":"Pod checkout-7d9 is crashlooping"},"startsAt":"2026-12-06T12:00:00Z","endsAt":"2026-12-06T12:05:00Z"},
		{"status":"resolved","labels":{"alertname":"HighLatency","severity":"warning"},"annotations":{"summary":"p99 latency recovered"},"startsAt":"2026-12-06T11:00:00Z","endsAt":"2026-12-06T12:00:00Z"}
	]}`
	var p AlertmanagerPayload
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	reqs, err := ParseAlertmanager(p)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(reqs) != 2 {
		t.Fatalf("got %d requests, want 2", len(reqs))
	}
	if reqs[0].Title != "KubePodCrashLooping" || reqs[0].Severity != model.SeverityCritical || reqs[0].Source != "alertmanager" {
		t.Errorf("first alert = %+v", reqs[0])
	}
	if reqs[1].Labels["__sentinel_resolved"] != "true" {
		t.Errorf("resolved alert not flagged: %+v", reqs[1])
	}
	if _, err := ParseAlertmanager(AlertmanagerPayload{}); err == nil {
		t.Errorf("empty payload accepted")
	}
}

func TestShouldDedup(t *testing.T) {
	now := time.Now()
	open := &model.Alert{Status: "firing", LastSeenAt: now.Add(-5 * time.Minute)}
	if !ShouldDedup(open, now) {
		t.Errorf("repeat within window should dedup")
	}
	stale := &model.Alert{Status: "firing", LastSeenAt: now.Add(-11 * time.Minute)}
	if ShouldDedup(stale, now) {
		t.Errorf("repeat outside window should not dedup")
	}
	resolved := &model.Alert{Status: "resolved", LastSeenAt: now}
	if ShouldDedup(resolved, now) {
		t.Errorf("resolved alert should not dedup")
	}
}
