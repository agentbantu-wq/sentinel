package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/ai"
	"github.com/agentbantu-wq/sentinel/internal/auth"
	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/notify"
	"github.com/agentbantu-wq/sentinel/internal/service"
	"github.com/agentbantu-wq/sentinel/internal/store"
)

// testServer boots the full HTTP stack on a MemoryStore and returns the
// test server plus an admin bearer token.
func testServer(t *testing.T) (*httptest.Server, string, *store.MemoryStore) {
	t.Helper()
	st := store.NewMemoryStore()
	d := notify.NewDispatcher(st, notify.NewLogNotifier(nil))
	svc := service.New(st, d)
	srv := New(Config{
		Store:     st,
		Service:   svc,
		AIRuntime: ai.NewDisabledRuntime(nil),
	})
	ts := httptest.NewServer(srv.Handler())

	ctx := context.Background()
	hash, err := auth.HashPassword("admin-pass")
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	admin := &model.User{Name: "Admin", Email: "admin@example.com", Role: "admin", PasswordHash: hash, CreatedAt: time.Now().UTC()}
	if err := st.CreateUser(ctx, admin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	// Log in to get a token.
	token := login(t, ts.URL, "admin@example.com", "admin-pass")
	return ts, token, st
}

func login(t *testing.T, base, email, password string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	resp, err := http.Post(base+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want 200", resp.StatusCode)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if out.Token == "" {
		t.Fatalf("empty token")
	}
	return out.Token
}

func doJSON(t *testing.T, method, url, token string, body any, wantStatus int) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode: %v", err)
		}
	}
	req, err := http.NewRequest(method, url, &buf)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s: status = %d, want %d", method, url, resp.StatusCode, wantStatus)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// TestEndToEndAlertToResolve is the Milestone 1 golden path, over real
// HTTP: create user/schedule/policy/service -> webhook alert -> incident
// exists and is triggered -> acknowledge -> resolve. It also proves the
// auth and integration-key gates work.
func TestEndToEndAlertToResolve(t *testing.T) {
	ts, token, st := testServer(t)
	defer ts.Close()
	ctx := context.Background()

	// Unauthenticated requests are rejected.
	resp, err := http.Get(ts.URL + "/api/v1/incidents")
	if err != nil {
		t.Fatalf("get incidents: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	// Create a responder.
	alice := doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Alice", "email": "alice@example.com", "role": "user", "password": "alice-pass",
	}, http.StatusCreated)
	aliceID := alice["id"].(string)

	// Weekly schedule: Alice on call from yesterday.
	sched := doJSON(t, "POST", ts.URL+"/api/v1/schedules", token, map[string]any{
		"name": "Primary", "timezone": "UTC",
		"rotations": []map[string]any{{
			"name": "weekly", "type": "weekly",
			"participants": []string{aliceID},
			"start":        time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339),
			"shift_hours":  168,
		}},
	}, http.StatusCreated)
	schedID := sched["id"].(string)

	// Escalation policy: page the schedule immediately.
	pol := doJSON(t, "POST", ts.URL+"/api/v1/policies", token, map[string]any{
		"name": "Default",
		"steps": []map[string]any{{
			"delay_minutes": 0,
			"targets":       []map[string]any{{"type": "schedule", "id": schedID}},
		}},
	}, http.StatusCreated)
	polID := pol["id"].(string)

	// Service with that policy.
	svc := doJSON(t, "POST", ts.URL+"/api/v1/services", token, map[string]any{
		"name": "checkout", "escalation_policy_id": polID,
	}, http.StatusCreated)
	key := svc["integration_key"].(string)
	svcID := svc["id"].(string)
	_ = svcID

	// Who is on call?
	oncall := doJSON(t, "GET", ts.URL+"/api/v1/schedules/"+schedID+"/oncall", token, nil, http.StatusOK)
	if oncall["user_id"] != aliceID {
		t.Fatalf("oncall user = %v, want %s", oncall["user_id"], aliceID)
	}

	// Ingest without a key is rejected.
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/ingest/generic",
		bytes.NewBufferString(`{"title":"DB down","severity":"critical"}`))
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingest no-key: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("ingest without key status = %d, want 401", resp.StatusCode)
	}

	// Ingest a real alert with the service key.
	req, _ = http.NewRequest("POST", ts.URL+"/api/v1/ingest/generic",
		bytes.NewBufferString(`{"title":"Checkout DB connection pool exhausted","severity":"critical","labels":{"job":"checkout"}}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentinel-Key", key)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest status = %d, want 202", resp.StatusCode)
	}
	var ing struct {
		IncidentID string `json:"incident_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ing); err != nil {
		t.Fatalf("decode ingest: %v", err)
	}
	if ing.IncidentID == "" {
		t.Fatalf("ingest returned no incident")
	}

	// Incident is triggered.
	inc := doJSON(t, "GET", ts.URL+"/api/v1/incidents/"+ing.IncidentID, token, nil, http.StatusOK)
	if inc["status"] != "triggered" {
		t.Fatalf("incident status = %v, want triggered", inc["status"])
	}

	// A notification was recorded for Alice (log channel).
	notes := doJSON(t, "GET", ts.URL+"/api/v1/incidents/"+ing.IncidentID+"/notifications", token, nil, http.StatusOK)
	noteList := notes["notifications"].([]any)
	if len(noteList) != 1 {
		t.Fatalf("notifications = %d, want 1", len(noteList))
	}
	if noteList[0].(map[string]any)["status"] != "sent" {
		t.Fatalf("notification status = %v, want sent", noteList[0].(map[string]any)["status"])
	}

	// Acknowledge, then resolve.
	acked := doJSON(t, "POST", ts.URL+"/api/v1/incidents/"+ing.IncidentID+"/ack", token, nil, http.StatusOK)
	if acked["status"] != "acknowledged" {
		t.Fatalf("after ack status = %v, want acknowledged", acked["status"])
	}
	resolved := doJSON(t, "POST", ts.URL+"/api/v1/incidents/"+ing.IncidentID+"/resolve", token, nil, http.StatusOK)
	if resolved["status"] != "resolved" {
		t.Fatalf("after resolve status = %v, want resolved", resolved["status"])
	}

	// Audit log captured the lifecycle.
	audit := doJSON(t, "GET", ts.URL+"/api/v1/audit?limit=50", token, nil, http.StatusOK)
	events := audit["events"].([]any)
	if len(events) == 0 {
		t.Fatalf("audit log is empty")
	}

	// Sanity: the store really holds one resolved incident.
	incs, _ := st.ListIncidents(ctx, "resolved", 10)
	if len(incs) != 1 {
		t.Fatalf("resolved incidents = %d, want 1", len(incs))
	}
}

func TestAlertmanagerIngest(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()

	alice := doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Alice", "email": "alice@example.com", "role": "user", "password": "alice-pass",
	}, http.StatusCreated)
	aliceID := alice["id"].(string)
	sched := doJSON(t, "POST", ts.URL+"/api/v1/schedules", token, map[string]any{
		"name": "Primary", "timezone": "UTC",
		"rotations": []map[string]any{{
			"name": "weekly", "type": "weekly", "participants": []string{aliceID},
			"start":       time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339),
			"shift_hours": 168,
		}},
	}, http.StatusCreated)
	pol := doJSON(t, "POST", ts.URL+"/api/v1/policies", token, map[string]any{
		"name": "Default",
		"steps": []map[string]any{{
			"delay_minutes": 0,
			"targets":       []map[string]any{{"type": "schedule", "id": sched["id"]}},
		}},
	}, http.StatusCreated)
	svc := doJSON(t, "POST", ts.URL+"/api/v1/services", token, map[string]any{
		"name": "checkout", "escalation_policy_id": pol["id"],
	}, http.StatusCreated)
	key := svc["integration_key"].(string)

	// Full real-world Alertmanager payload: the standard fields a real
	// Alertmanager sends (fingerprint, generatorURL, externalURL,
	// groupKey, commonLabels/Annotations) plus a field from a newer
	// Alertmanager than this code knows about — ingestion must accept
	// all of it (QA 2026-12-06, F1).
	payload := `{"receiver":"sentinel","status":"firing","version":"4","groupKey":"{}:{alertname=\"KubePodCrashLooping\"}","truncatedAlerts":0,"externalURL":"http://alertmanager:9093","groupLabels":{"alertname":"KubePodCrashLooping"},"commonLabels":{"alertname":"KubePodCrashLooping","severity":"critical"},"commonAnnotations":{"summary":"pod crashlooping"},"alerts":[
		{"status":"firing","labels":{"alertname":"KubePodCrashLooping","severity":"critical","pod":"checkout-7d4f"},"annotations":{"summary":"checkout pod crashlooping"},"startsAt":"2026-12-06T12:00:00Z","endsAt":"2026-12-06T12:05:00Z","generatorURL":"http://prometheus:9090/graph?g0.expr=up","fingerprint":"abc123","futureFieldFromNewerAM":"must-be-tolerated"},
		{"status":"firing","labels":{"alertname":"HighErrorRate","severity":"warning"},"annotations":{"summary":"5xx rate above 5%"},"startsAt":"2026-12-06T12:00:00Z","endsAt":"2026-12-06T12:05:00Z","generatorURL":"http://prometheus:9090/graph?g0.expr=err","fingerprint":"def456"}
	]}`
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/ingest/alertmanager", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentinel-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest status = %d, want 202", resp.StatusCode)
	}
	var out struct {
		Results []struct {
			IncidentID string `json:"incident_id"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(out.Results) != 2 {
		t.Fatalf("results = %d, want 2", len(out.Results))
	}
	if out.Results[0].IncidentID == "" || out.Results[1].IncidentID == "" {
		t.Fatalf("missing incident IDs: %+v", out.Results)
	}
	if out.Results[0].IncidentID == out.Results[1].IncidentID {
		t.Fatalf("two distinct alerts collapsed into one incident")
	}
}

// mustService creates a user, a schedule with that user on call, a policy
// paging the schedule, and a service on the policy; it returns the service's
// integration key.
func mustService(t *testing.T, ts *httptest.Server, token string) string {
	t.Helper()
	alice := doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Alice", "email": "alice@example.com", "role": "user", "password": "alice-pass",
	}, http.StatusCreated)
	aliceID := alice["id"].(string)
	sched := doJSON(t, "POST", ts.URL+"/api/v1/schedules", token, map[string]any{
		"name": "Primary", "timezone": "UTC",
		"rotations": []map[string]any{{
			"name": "weekly", "type": "weekly", "participants": []string{aliceID},
			"start":       time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339),
			"shift_hours": 168,
		}},
	}, http.StatusCreated)
	pol := doJSON(t, "POST", ts.URL+"/api/v1/policies", token, map[string]any{
		"name": "Default",
		"steps": []map[string]any{{
			"delay_minutes": 0,
			"targets":       []map[string]any{{"type": "schedule", "id": sched["id"]}},
		}},
	}, http.StatusCreated)
	svc := doJSON(t, "POST", ts.URL+"/api/v1/services", token, map[string]any{
		"name": "checkout", "escalation_policy_id": pol["id"],
	}, http.StatusCreated)
	return svc["integration_key"].(string)
}

func postAM(t *testing.T, ts *httptest.Server, key, payload string, wantStatus int) map[string]any {
	t.Helper()
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/ingest/alertmanager", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentinel-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("ingest status = %d, want %d", resp.StatusCode, wantStatus)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// TestAlertmanagerAutoResolve proves the resolved path end to end: a firing
// Alertmanager alert creates an incident, and the matching resolved alert
// (same labels, status resolved) auto-resolves it. QA 2026-12-06 found
// this silently did nothing: the resolved alert hashed to a different
// fingerprint because __sentinel_resolved was part of the hash.
func TestAlertmanagerAutoResolve(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	key := mustService(t, ts, token)

	fire := `{"receiver":"sentinel","status":"firing","alerts":[
		{"status":"firing","labels":{"alertname":"KubePodCrashLooping","severity":"critical","pod":"checkout-7d4f"},"annotations":{"summary":"crashlooping"},"startsAt":"2026-12-06T12:00:00Z","endsAt":"2026-12-06T12:05:00Z","generatorURL":"http://prometheus:9090/graph","fingerprint":"abc123"}
	]}`
	out := postAM(t, ts, key, fire, http.StatusAccepted)
	results := out["results"].([]any)
	if len(results) != 1 {
		t.Fatalf("firing results = %d, want 1", len(results))
	}
	incidentID := results[0].(map[string]any)["incident_id"].(string)

	resolved := `{"receiver":"sentinel","status":"resolved","alerts":[
		{"status":"resolved","labels":{"alertname":"KubePodCrashLooping","severity":"critical","pod":"checkout-7d4f"},"annotations":{"summary":"crashlooping"},"startsAt":"2026-12-06T12:00:00Z","endsAt":"2026-12-06T12:10:00Z","generatorURL":"http://prometheus:9090/graph","fingerprint":"abc123"}
	]}`
	out = postAM(t, ts, key, resolved, http.StatusAccepted)
	results = out["results"].([]any)
	if len(results) != 1 || results[0].(map[string]any)["resolved"] != true {
		t.Fatalf("resolved results = %+v, want one resolved=true", results)
	}
	if got := results[0].(map[string]any)["incident_id"]; got != incidentID {
		t.Fatalf("resolved incident = %v, want %s", got, incidentID)
	}
	inc := doJSON(t, "GET", ts.URL+"/api/v1/incidents/"+incidentID, token, nil, http.StatusOK)
	if inc["status"] != "resolved" {
		t.Fatalf("incident status = %v, want resolved", inc["status"])
	}
}

// TestCreateUserPasswordMinLength: passwords shorter than 8 characters are
// rejected server-side (QA 2026-12-06, O1).
func TestCreateUserPasswordMinLength(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Short", "email": "short@example.com", "role": "user", "password": "abc12",
	}, http.StatusBadRequest)
	doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Ok", "email": "ok@example.com", "role": "user", "password": "12345678",
	}, http.StatusCreated)
}

func postGeneric(t *testing.T, ts *httptest.Server, key, title string, wantStatus int) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"title": title, "severity": "critical", "source": "qa"})
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/ingest/generic", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Sentinel-Key", key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Fatalf("ingest status = %d, want %d", resp.StatusCode, wantStatus)
	}
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out
}

// TestIncidentTimeline: fire -> ack -> resolve produces a timeline with
// the three lifecycle events in order plus the page notification, and
// time-to-ack / time-to-resolve in seconds.
func TestIncidentTimeline(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	key := mustService(t, ts, token)
	out := postGeneric(t, ts, key, "Timeline probe", http.StatusAccepted)
	incidentID := out["incident_id"].(string)
	doJSON(t, "POST", ts.URL+"/api/v1/incidents/"+incidentID+"/ack", token, nil, http.StatusOK)
	doJSON(t, "POST", ts.URL+"/api/v1/incidents/"+incidentID+"/resolve", token, nil, http.StatusOK)
	tl := doJSON(t, "GET", ts.URL+"/api/v1/incidents/"+incidentID+"/timeline", token, nil, http.StatusOK)
	events, ok := tl["events"].([]any)
	if !ok || len(events) < 4 {
		t.Fatalf("timeline events = %+v, want >= 4", tl["events"])
	}
	kinds := []string{}
	prev := ""
	for _, e := range events {
		ev := e.(map[string]any)
		kinds = append(kinds, ev["kind"].(string))
		at := ev["at"].(string)
		if at < prev {
			t.Fatalf("timeline out of order at %v", ev)
		}
		prev = at
	}
	for _, want := range []string{"triggered", "acknowledged", "resolved", "notification"} {
		found := false
		for _, k := range kinds {
			if k == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("timeline kinds = %v, missing %q", kinds, want)
		}
	}
	if _, ok := tl["time_to_ack_seconds"]; !ok {
		t.Fatalf("timeline missing time_to_ack_seconds: %+v", tl)
	}
	if _, ok := tl["time_to_resolve_seconds"]; !ok {
		t.Fatalf("timeline missing time_to_resolve_seconds: %+v", tl)
	}
}

// TestStormsEndpoint: 5 distinct alerts for one service inside 10 minutes
// is a storm; 2 alerts for another service is not.
func TestStormsEndpoint(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	key := mustService(t, ts, token)
	for i := 0; i < 5; i++ {
		postGeneric(t, ts, key, "Storm alert "+string(rune('A'+i)), http.StatusAccepted)
	}
	// Second service with only 2 alerts.
	svc2 := doJSON(t, "POST", ts.URL+"/api/v1/services", token, map[string]any{
		"name": "quiet", "escalation_policy_id": mustPolicyForStorms(t, ts, token),
	}, http.StatusCreated)
	key2 := svc2["integration_key"].(string)
	for i := 0; i < 2; i++ {
		postGeneric(t, ts, key2, "Quiet alert "+string(rune('A'+i)), http.StatusAccepted)
	}
	res := doJSON(t, "GET", ts.URL+"/api/v1/storms", token, nil, http.StatusOK)
	storms, ok := res["storms"].([]any)
	if !ok || len(storms) != 1 {
		t.Fatalf("storms = %+v, want exactly 1", res["storms"])
	}
	s := storms[0].(map[string]any)
	if s["service_name"] != "checkout" || int(s["alert_count"].(float64)) != 5 {
		t.Fatalf("storm = %+v, want checkout/5", s)
	}
	if int(s["distinct_fingerprints"].(float64)) != 5 {
		t.Fatalf("storm distinct fingerprints = %v, want 5", s["distinct_fingerprints"])
	}
}

func mustPolicyForStorms(t *testing.T, ts *httptest.Server, token string) string {
	t.Helper()
	alice := doJSON(t, "POST", ts.URL+"/api/v1/users", token, map[string]any{
		"name": "Alice2", "email": "alice2@example.com", "role": "user", "password": "alice-pass",
	}, http.StatusCreated)
	sched := doJSON(t, "POST", ts.URL+"/api/v1/schedules", token, map[string]any{
		"name": "Primary2", "timezone": "UTC",
		"rotations": []map[string]any{{
			"name": "weekly", "type": "weekly", "participants": []string{alice["id"].(string)},
			"start":       time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339),
			"shift_hours": 168,
		}},
	}, http.StatusCreated)
	pol := doJSON(t, "POST", ts.URL+"/api/v1/policies", token, map[string]any{
		"name": "Default2",
		"steps": []map[string]any{{
			"delay_minutes": 0,
			"targets":       []map[string]any{{"type": "schedule", "id": sched["id"]}},
		}},
	}, http.StatusCreated)
	return pol["id"].(string)
}

// TestPolicySimulate: a dry run returns the exact page sequence for a
// 3am fire time, resolves the on-call user by name, and creates
// no notifications and no audit events (a simulation must not page).
// The fire time is today's 03:00 UTC, not a fixed calendar date:
// mustService anchors the rotation at now-24h with a 168h shift, so a
// hard-coded date falls before the rotation start once the calendar
// moves past it and the on-call user stops resolving.
func TestPolicySimulate(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	key := mustService(t, ts, token)
	_ = key
	// Build a two-step policy: schedule now, team in 5 minutes.
	alice := doJSON(t, "GET", ts.URL+"/api/v1/users", token, nil, http.StatusOK)
	_ = alice
	users := alice["users"].([]any)
	aliceID := users[0].(map[string]any)["id"].(string)
	team := doJSON(t, "POST", ts.URL+"/api/v1/teams", token, map[string]any{
		"name": "Platform", "member_ids": []string{aliceID},
	}, http.StatusCreated)
	scheds := doJSON(t, "GET", ts.URL+"/api/v1/schedules", token, nil, http.StatusOK)
	schedID := scheds["schedules"].([]any)[0].(map[string]any)["id"].(string)
	pol := doJSON(t, "POST", ts.URL+"/api/v1/policies", token, map[string]any{
		"name": "Night",
		"steps": []map[string]any{
			{"delay_minutes": 0, "targets": []map[string]any{{"type": "schedule", "id": schedID}}},
			{"delay_minutes": 5, "targets": []map[string]any{{"type": "team", "id": team["id"]}}},
		},
	}, http.StatusCreated)
	polID := pol["id"].(string)

	before := doJSON(t, "GET", ts.URL+"/api/v1/audit?limit=500", token, nil, http.StatusOK)
	beforeCount := len(before["events"].([]any))

	now := time.Now().UTC()
	at := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	body, _ := json.Marshal(map[string]any{"at": at.Format(time.RFC3339)})
	req, _ := http.NewRequest("POST", ts.URL+"/api/v1/policies/"+polID+"/simulate", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("simulate: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("simulate status = %d, want 200", resp.StatusCode)
	}
	var out struct {
		Steps []struct {
			Step    int       `json:"step"`
			FireAt  time.Time `json:"fire_at"`
			Targets []struct {
				Type       string `json:"type"`
				Name       string `json:"name"`
				OnCallUser string `json:"on_call_user"`
			} `json:"targets"`
		} `json:"steps"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode simulate: %v", err)
	}
	if len(out.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(out.Steps))
	}
	want0 := at
	want1 := at.Add(5 * time.Minute)
	if !out.Steps[0].FireAt.Equal(want0) || !out.Steps[1].FireAt.Equal(want1) {
		t.Fatalf("fire times = %v, %v; want %v, %v", out.Steps[0].FireAt, out.Steps[1].FireAt, want0, want1)
	}
	if out.Steps[0].Targets[0].Type != "schedule" || out.Steps[0].Targets[0].OnCallUser == "" {
		t.Fatalf("step 0 target = %+v, want schedule with on-call user resolved", out.Steps[0].Targets[0])
	}
	if out.Steps[1].Targets[0].Type != "team" || out.Steps[1].Targets[0].Name != "Platform" {
		t.Fatalf("step 1 target = %+v, want team Platform", out.Steps[1].Targets[0])
	}
	after := doJSON(t, "GET", ts.URL+"/api/v1/audit?limit=500", token, nil, http.StatusOK)
	if len(after["events"].([]any)) != beforeCount {
		t.Fatalf("simulate created audit events: before %d, after %d", beforeCount, len(after["events"].([]any)))
	}
}

func TestAIInvestigateIsDisabled(t *testing.T) {
	ts, token, _ := testServer(t)
	defer ts.Close()
	doJSON(t, "POST", ts.URL+"/api/v1/ai/investigate/whatever", token, nil, http.StatusServiceUnavailable)
}

func TestHealthz(t *testing.T) {
	ts, _, _ := testServer(t)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("healthz: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz status = %d, want 200", resp.StatusCode)
	}
}
