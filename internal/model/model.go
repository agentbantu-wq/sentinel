// Package model defines Sentinel's core domain types.
//
// These types are the bounded contexts of the modular monolith:
// identity (User/Team), scheduling (Schedule/Rotation/Override),
// routing (Service/EscalationPolicy), alerting (Alert), response
// (Incident/Notification) and accountability (AuditEvent).
//
// A note on honesty: every timestamped field is set by the server, never
// trusted from client input. Severity is validated at ingestion.
package model

import "time"

// User is a responder. PasswordHash is never serialized in API responses.
type User struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Email        string    `json:"email"`
	Phone        string    `json:"phone,omitempty"`
	Role         string    `json:"role"` // "admin" or "user"
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
}

// Team groups users who own services together.
type Team struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	MemberIDs   []string  `json:"member_ids"`
	CreatedAt   time.Time `json:"created_at"`
}

// Service is a monitored thing that can page someone. Its IntegrationKey
// authenticates alert ingestion for that service; rotate it like a secret.
type Service struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Description        string    `json:"description,omitempty"`
	TeamID             string    `json:"team_id,omitempty"`
	EscalationPolicyID string    `json:"escalation_policy_id"`
	IntegrationKey     string    `json:"integration_key,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
}

// RotationType controls how a rotation hands off.
type RotationType string

const (
	RotationWeekly RotationType = "weekly"
	RotationDaily  RotationType = "daily"
	RotationHourly RotationType = "hourly"
)

// Rotation is one handoff cycle inside a Schedule. Participants rotate in
// order; ShiftHours is the length of one person's shift. Start is the
// moment the first participant's first shift began (in the schedule's
// timezone, stored as UTC).
type Rotation struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Type         RotationType `json:"type"`
	Participants []string     `json:"participants"` // user IDs, in order
	Start        time.Time    `json:"start"`
	ShiftHours   int          `json:"shift_hours"`
}

// Override temporarily replaces the computed on-call user for a window.
type Override struct {
	ID         string    `json:"id"`
	ScheduleID string    `json:"schedule_id"`
	UserID     string    `json:"user_id"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"`
	CreatedAt  time.Time `json:"created_at"`
}

// Schedule is a named on-call calendar in a timezone, with rotations and
// overrides. A schedule may have several rotations (e.g. primary + secondary).
type Schedule struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Timezone   string     `json:"timezone"` // IANA name, e.g. "America/Chicago"
	Rotations  []Rotation `json:"rotations"`
	CreatedAt  time.Time  `json:"created_at"`
}

// TargetType identifies what an escalation step notifies.
type TargetType string

const (
	TargetUser     TargetType = "user"
	TargetSchedule TargetType = "schedule"
	TargetTeam     TargetType = "team"
)

// Target is one notification destination inside an escalation step.
type Target struct {
	Type TargetType `json:"type"`
	ID   string     `json:"id"` // user ID, schedule ID, or team ID
}

// EscalationStep waits DelayMinutes after the previous step (0 for the
// first step: notify immediately when the incident triggers) and then
// notifies all of its targets.
type EscalationStep struct {
	DelayMinutes int      `json:"delay_minutes"`
	Targets      []Target `json:"targets"`
}

// EscalationPolicy is the deterministic paging contract for a service.
// Repeat is how many extra times the whole policy re-runs after the last
// step (0 = run once). Acknowledgement stops all further steps.
type EscalationPolicy struct {
	ID        string           `json:"id"`
	Name      string           `json:"name"`
	Steps     []EscalationStep `json:"steps"`
	Repeat    int              `json:"repeat"`
	CreatedAt time.Time        `json:"created_at"`
}

// Severity values, in order.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Alert is a normalized monitoring signal. Fingerprint is a stable hash of
// service + title + sorted labels; alerts with the same fingerprint are
// deduplicated into one incident while the dedup window holds.
type Alert struct {
	ID          string            `json:"id"`
	ServiceID   string            `json:"service_id"`
	Fingerprint string            `json:"fingerprint"`
	Title       string            `json:"title"`
	Summary     string            `json:"summary,omitempty"`
	Severity    string            `json:"severity"`
	Status      string            `json:"status"` // "firing" or "resolved"
	Source      string            `json:"source"`
	Labels      map[string]string `json:"labels,omitempty"`
	DedupCount  int               `json:"dedup_count"`
	CreatedAt   time.Time         `json:"created_at"`
	LastSeenAt  time.Time         `json:"last_seen_at"`
}

// IncidentStatus values for the response lifecycle.
const (
	IncidentTriggered     = "triggered"
	IncidentAcknowledged  = "acknowledged"
	IncidentResolved      = "resolved"
)

// Incident is one response effort for an alert. EscalationStep is the index
// of the next policy step to run; NextEscalationAt is when it is due.
// Escalation is purely time-driven — no AI is involved in this path (see
// ADR-0002).
type Incident struct {
	ID               string     `json:"id"`
	ServiceID        string     `json:"service_id"`
	AlertID          string     `json:"alert_id"`
	Title            string     `json:"title"`
	Severity         string     `json:"severity"`
	Status           string     `json:"status"`
	AssignedUserID   string     `json:"assigned_user_id,omitempty"`
	EscalationStep   int        `json:"escalation_step"`
	EscalationsRun   int        `json:"escalations_run"`
	NextEscalationAt *time.Time `json:"next_escalation_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	AckedAt          *time.Time `json:"acked_at,omitempty"`
	AckedBy          string     `json:"acked_by,omitempty"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy       string     `json:"resolved_by,omitempty"`
	Occurrences      int        `json:"occurrences"`
}

// NotificationChannel values.
const (
	ChannelLog   = "log"
	ChannelEmail = "email"
	ChannelSMS   = "sms"
	ChannelVoice = "voice"
	ChannelSlack = "slack"
)

// Notification is one delivery attempt to one responder for one incident.
type Notification struct {
	ID         string     `json:"id"`
	IncidentID string     `json:"incident_id"`
	UserID     string     `json:"user_id"`
	Channel    string     `json:"channel"`
	Address    string     `json:"address"`
	Status     string     `json:"status"` // "queued", "sent", "failed"
	Error      string     `json:"error,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	SentAt     *time.Time `json:"sent_at,omitempty"`
}

// AuditEvent is an immutable record of who did what. The audit log is
// append-only: there is no update or delete path for it anywhere in the
// codebase.
type AuditEvent struct {
	ID         string    `json:"id"`
	Actor      string    `json:"actor"` // user ID, "system", or "webhook:<service>"
	Action     string    `json:"action"`
	EntityType string    `json:"entity_type"`
	EntityID   string    `json:"entity_id"`
	Detail     string    `json:"detail,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// SessionToken is a login session. Only the hash is stored.
type SessionToken struct {
	TokenHash string    `json:"-"`
	UserID    string    `json:"user_id"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}
