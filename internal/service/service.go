// Package service is Sentinel's application layer: the only place that
// coordinates the store, the escalation engine, the notifiers and the
// audit log. HTTP handlers and the background worker both call into it;
// neither contains business logic of its own.
//
// The paging path is deliberately linear and boring:
// Ingest -> dedup -> alert -> incident -> notify step 0 -> worker
// escalates on a timer. There is no AI anywhere in this path (ADR-0002).
package service

import (
	"context"
	"fmt"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/alert"
	"github.com/agentbantu-wq/sentinel/internal/escalation"
	"github.com/agentbantu-wq/sentinel/internal/incident"
	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/notify"
	"github.com/agentbantu-wq/sentinel/internal/schedule"
	"github.com/agentbantu-wq/sentinel/internal/store"
)

// Service coordinates ingestion, lifecycle and escalation.
type Service struct {
	store      store.Store
	dispatcher *notify.Dispatcher
	now        func() time.Time
}

// New builds a Service. now defaults to time.Now (UTC); tests inject a clock.
func New(s store.Store, d *notify.Dispatcher) *Service {
	return &Service{store: s, dispatcher: d, now: func() time.Time { return time.Now().UTC() }}
}

// NewWithClock is New with an injectable clock (tests only).
func NewWithClock(s store.Store, d *notify.Dispatcher, now func() time.Time) *Service {
	return &Service{store: s, dispatcher: d, now: now}
}

// IngestResult describes what happened to one incoming alert.
type IngestResult struct {
	AlertID      string `json:"alert_id"`
	IncidentID   string `json:"incident_id,omitempty"`
	Deduplicated bool   `json:"deduplicated"`
	Resolved     bool   `json:"resolved"`
}

// Ingest processes one normalized alert for a service:
//   - resolve: if the payload marks the alert resolved, resolve the
//     matching open incident (Alertmanager resolved alerts).
//   - dedup: a repeat inside the window folds into the existing alert
//     and incident (occurrence count +1) and pages nobody.
//   - new: create the alert and a triggered incident, then fire
//     escalation step 0 immediately.
func (s *Service) Ingest(ctx context.Context, serviceID string, req alert.IngestRequest) (*IngestResult, error) {
	now := s.now()
	svc, err := s.store.GetService(ctx, serviceID)
	if err != nil {
		return nil, fmt.Errorf("service %s: %w", serviceID, err)
	}
	fp := alert.Fingerprint(serviceID, req.Title, req.Labels)

	if req.Labels["__sentinel_resolved"] == "true" {
		return s.resolveByFingerprint(ctx, svc, fp, now)
	}

	existing, err := s.store.GetOpenAlertByFingerprint(ctx, serviceID, fp)
	if err == nil && alert.ShouldDedup(existing, now) {
		// Dedup only when an open incident exists for this alert. If
		// the incident was resolved without resolving the alert (a
		// stale firing alert), close it and fall through to a fresh
		// alert + incident instead of swallowing the signal.
		incs, _ := s.store.ListIncidents(ctx, "", 0)
		for _, inc := range incs {
			if inc.AlertID == existing.ID && inc.Status != model.IncidentResolved {
				existing.DedupCount++
				existing.LastSeenAt = now
				if err := s.store.UpdateAlert(ctx, existing); err != nil {
					return nil, err
				}
				inc.Occurrences++
				_ = s.store.UpdateIncident(ctx, inc)
				_ = s.audit(ctx, "system", "alert.deduped", "incident", inc.ID,
					fmt.Sprintf("occurrence %d of %q", inc.Occurrences, req.Title))
				return &IngestResult{AlertID: existing.ID, IncidentID: inc.ID, Deduplicated: true}, nil
			}
		}
		existing.Status = "resolved"
		existing.LastSeenAt = now
		_ = s.store.UpdateAlert(ctx, existing)
	}

	a := &model.Alert{
		ServiceID:   serviceID,
		Fingerprint: fp,
		Title:       req.Title,
		Summary:     req.Summary,
		Severity:    req.Severity,
		Status:      "firing",
		Source:      req.Source,
		Labels:      req.Labels,
		DedupCount:  1,
		CreatedAt:   now,
		LastSeenAt:  now,
	}
	if err := s.store.CreateAlert(ctx, a); err != nil {
		return nil, err
	}
	pol, err := s.store.GetPolicy(ctx, svc.EscalationPolicyID)
	if err != nil {
		return nil, fmt.Errorf("escalation policy %s: %w", svc.EscalationPolicyID, err)
	}
	inc := &model.Incident{
		ServiceID:        serviceID,
		AlertID:          a.ID,
		Title:            req.Title,
		Severity:         req.Severity,
		Status:           model.IncidentTriggered,
		EscalationStep:   0,
		NextEscalationAt: escalation.FirstDue(pol, now),
		CreatedAt:        now,
		Occurrences:      1,
	}
	if err := s.store.CreateIncident(ctx, inc); err != nil {
		return nil, err
	}
	_ = s.audit(ctx, "webhook:"+svc.Name, "incident.triggered", "incident", inc.ID,
		fmt.Sprintf("%s (%s)", req.Title, req.Severity))
	// Fire step 0 immediately: the first page goes out with the incident,
	// not on the next worker tick.
	s.fireStep(ctx, pol, inc, 0, now)
	return &IngestResult{AlertID: a.ID, IncidentID: inc.ID}, nil
}

func (s *Service) resolveByFingerprint(ctx context.Context, svc *model.Service, fp string, now time.Time) (*IngestResult, error) {
	existing, err := s.store.GetOpenAlertByFingerprint(ctx, svc.ID, fp)
	if err != nil {
		// No open alert: nothing to resolve. Not an error — monitoring
		// systems routinely resolve alerts we never saw fire.
		return &IngestResult{Resolved: true}, nil
	}
	existing.Status = "resolved"
	existing.LastSeenAt = now
	_ = s.store.UpdateAlert(ctx, existing)
	incs, _ := s.store.ListIncidents(ctx, "", 0)
	for _, inc := range incs {
		if inc.AlertID == existing.ID && inc.Status != model.IncidentResolved {
			_ = incident.Resolve(inc, "system", now)
			_ = s.store.UpdateIncident(ctx, inc)
			_ = s.audit(ctx, "system", "incident.auto-resolved", "incident", inc.ID, "alert resolved by source")
			return &IngestResult{AlertID: existing.ID, IncidentID: inc.ID, Resolved: true}, nil
		}
	}
	return &IngestResult{AlertID: existing.ID, Resolved: true}, nil
}

// Acknowledge moves an incident to acknowledged. Ack stops escalation.
func (s *Service) Acknowledge(ctx context.Context, incidentID, userID string) (*model.Incident, error) {
	inc, err := s.store.GetIncident(ctx, incidentID)
	if err != nil {
		return nil, err
	}
	if err := incident.Acknowledge(inc, userID, s.now()); err != nil {
		return nil, err
	}
	if err := s.store.UpdateIncident(ctx, inc); err != nil {
		return nil, err
	}
	_ = s.audit(ctx, userID, "incident.acknowledged", "incident", inc.ID, "")
	return inc, nil
}

// Resolve moves an incident to resolved. Resolving an incident also
// resolves its alert, so a later repeat of the same signal opens a
// fresh incident instead of being swallowed by dedup.
func (s *Service) Resolve(ctx context.Context, incidentID, userID string) (*model.Incident, error) {
	inc, err := s.store.GetIncident(ctx, incidentID)
	if err != nil {
		return nil, err
	}
	if err := incident.Resolve(inc, userID, s.now()); err != nil {
		return nil, err
	}
	if err := s.store.UpdateIncident(ctx, inc); err != nil {
		return nil, err
	}
	if a, err := s.store.GetAlert(ctx, inc.AlertID); err == nil && a.Status == "firing" {
		a.Status = "resolved"
		a.LastSeenAt = s.now()
		_ = s.store.UpdateAlert(ctx, a)
	}
	_ = s.audit(ctx, userID, "incident.resolved", "incident", inc.ID, "")
	return inc, nil
}

// ProcessEscalations runs one pass of the escalation worker: for every
// triggered incident whose next step is due, fire that step. It is safe
// to run concurrently with ingestion; the incident cursor
// (EscalationStep/NextEscalationAt) is the single source of truth.
func (s *Service) ProcessEscalations(ctx context.Context) (int, error) {
	now := s.now()
	incs, err := s.store.ListOpenIncidents(ctx)
	if err != nil {
		return 0, err
	}
	fired := 0
	for _, inc := range incs {
		svc, err := s.store.GetService(ctx, inc.ServiceID)
		if err != nil {
			continue
		}
		pol, err := s.store.GetPolicy(ctx, svc.EscalationPolicyID)
		if err != nil {
			continue
		}
		plan := escalation.Next(pol, inc, now)
		if !plan.Due {
			continue
		}
		s.fireStep(ctx, pol, inc, plan.Step, now)
		fired++
	}
	return fired, nil
}

// fireStep notifies every target of policy step stepIdx for incident inc,
// then advances the incident cursor. If the policy is exhausted, the
// cursor records the completed run (repeat logic lives in escalation.Next).
func (s *Service) fireStep(ctx context.Context, pol *model.EscalationPolicy, inc *model.Incident, stepIdx int, now time.Time) {
	targets := escalation.TargetsFor(pol, stepIdx)
	userIDs := s.resolveTargets(ctx, targets, now)
	// Notify each responder once per step, on every enabled channel
	// (log always; email only when SMTP is configured — the main
	// package registers the email notifier only then, so an unconfigured
	// channel never produces a misleading "sent" row).
	for _, uid := range userIDs {
		u, err := s.store.GetUser(ctx, uid)
		if err != nil {
			continue
		}
		for _, channel := range s.dispatcher.Channels() {
			n := &model.Notification{
				IncidentID: inc.ID,
				UserID:     uid,
				Channel:    channel,
				Address:    addressFor(u, channel),
				Status:     "queued",
				CreatedAt:  now,
			}
			if err := s.store.CreateNotification(ctx, n); err != nil {
				continue
			}
			s.dispatcher.Dispatch(ctx, n, u, inc)
		}
		if inc.AssignedUserID == "" {
			inc.AssignedUserID = uid
		}
	}
	nextStep, nextAt, done := escalation.Advance(pol, inc, stepIdx, now)
	if done {
		inc.EscalationStep = nextStep // == len(steps): exhausted
		inc.EscalationsRun++
		inc.NextEscalationAt = nil
	} else {
		inc.EscalationStep = nextStep
		inc.NextEscalationAt = nextAt
	}
	_ = s.store.UpdateIncident(ctx, inc)
	_ = s.audit(ctx, "system", "escalation.step-fired", "incident", inc.ID,
		fmt.Sprintf("step %d -> %d responder(s)", stepIdx, len(userIDs)))
}

// resolveTargets turns policy targets into user IDs: a user target is
// itself; a schedule target is whoever is on call now; a team target is
// all of its members.
func (s *Service) resolveTargets(ctx context.Context, targets []model.Target, now time.Time) []string {
	seen := map[string]bool{}
	var out []string
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, t := range targets {
		switch t.Type {
		case model.TargetUser:
			add(t.ID)
		case model.TargetSchedule:
			sch, err := s.store.GetSchedule(ctx, t.ID)
			if err != nil {
				continue
			}
			overrides, _ := s.store.ListOverrides(ctx, t.ID)
			add(schedule.OnCallAt(sch, overrides, now))
		case model.TargetTeam:
			team, err := s.store.GetTeam(ctx, t.ID)
			if err != nil {
				continue
			}
			for _, m := range team.MemberIDs {
				add(m)
			}
		}
	}
	return out
}

func addressFor(u *model.User, channel string) string {
	switch channel {
	case model.ChannelEmail:
		return u.Email
	case model.ChannelSMS, model.ChannelVoice:
		return u.Phone
	default:
		return u.Email
	}
}

func (s *Service) audit(ctx context.Context, actor, action, entityType, entityID, detail string) error {
	return s.store.LogAudit(ctx, &model.AuditEvent{
		Actor:      actor,
		Action:     action,
		EntityType: entityType,
		EntityID:   entityID,
		Detail:     detail,
		CreatedAt:  s.now(),
	})
}
