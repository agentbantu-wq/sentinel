package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// NewID returns a random 128-bit hex identifier.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failing is fatal to ID uniqueness; fall back to time.
		return hex.EncodeToString([]byte(time.Now().Format(time.RFC3339Nano)))[:32]
	}
	return hex.EncodeToString(b[:])
}

// MemoryStore is a thread-safe in-memory Store. It exists so the server,
// the tests and local development can run with zero infrastructure, and so
// the domain logic is exercised against the same interface the Postgres
// implementation serves. It is not a production store: data does not
// survive a restart.
type MemoryStore struct {
	mu            sync.RWMutex
	users         map[string]*model.User
	usersByEmail  map[string]*model.User
	teams         map[string]*model.Team
	services      map[string]*model.Service
	servicesByKey map[string]*model.Service
	schedules    map[string]*model.Schedule
	overrides     map[string][]*model.Override
	policies      map[string]*model.EscalationPolicy
	alerts        map[string]*model.Alert
	incidents     map[string]*model.Incident
	notifications map[string]*model.Notification
	audit         []*model.AuditEvent
	sessions      map[string]*model.SessionToken
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		users:         map[string]*model.User{},
		usersByEmail:  map[string]*model.User{},
		teams:         map[string]*model.Team{},
		services:      map[string]*model.Service{},
		servicesByKey: map[string]*model.Service{},
		schedules:     map[string]*model.Schedule{},
		overrides:     map[string][]*model.Override{},
		policies:      map[string]*model.EscalationPolicy{},
		alerts:        map[string]*model.Alert{},
		incidents:     map[string]*model.Incident{},
		notifications: map[string]*model.Notification{},
		sessions:      map[string]*model.SessionToken{},
	}
}

func (m *MemoryStore) Ping(context.Context) error { return nil }
func (m *MemoryStore) Close() error               { return nil }

// clone helpers keep callers from mutating stored state.
func cloneUser(u *model.User) *model.User   { c := *u; return &c }
func cloneTeam(t *model.Team) *model.Team   { c := *t; c.MemberIDs = append([]string(nil), t.MemberIDs...); return &c }
func cloneService(s *model.Service) *model.Service {
	c := *s
	return &c
}
func cloneSchedule(s *model.Schedule) *model.Schedule {
	c := *s
	c.Rotations = append([]model.Rotation(nil), s.Rotations...)
	for i := range c.Rotations {
		c.Rotations[i].Participants = append([]string(nil), s.Rotations[i].Participants...)
	}
	return &c
}
func clonePolicy(p *model.EscalationPolicy) *model.EscalationPolicy {
	c := *p
	c.Steps = append([]model.EscalationStep(nil), p.Steps...)
	for i := range c.Steps {
		c.Steps[i].Targets = append([]model.Target(nil), p.Steps[i].Targets...)
	}
	return &c
}
func cloneAlert(a *model.Alert) *model.Alert {
	c := *a
	c.Labels = map[string]string{}
	for k, v := range a.Labels {
		c.Labels[k] = v
	}
	return &c
}
func cloneIncident(i *model.Incident) *model.Incident { c := *i; return &c }
func cloneNotification(n *model.Notification) *model.Notification {
	c := *n
	return &c
}

func (m *MemoryStore) CreateUser(ctx context.Context, u *model.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.usersByEmail[u.Email]; ok {
		return ErrConflict
	}
	if u.ID == "" {
		u.ID = NewID()
	}
	m.users[u.ID] = cloneUser(u)
	m.usersByEmail[u.Email] = m.users[u.ID]
	return nil
}

func (m *MemoryStore) GetUser(_ context.Context, id string) (*model.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.users[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneUser(u), nil
}

func (m *MemoryStore) GetUserByEmail(_ context.Context, email string) (*model.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	u, ok := m.usersByEmail[email]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneUser(u), nil
}

func (m *MemoryStore) ListUsers(context.Context) ([]*model.User, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, cloneUser(u))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) UpdateUser(ctx context.Context, u *model.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.users[u.ID]
	if !ok {
		return ErrNotFound
	}
	if old.Email != u.Email {
		if _, clash := m.usersByEmail[u.Email]; clash {
			return ErrConflict
		}
		delete(m.usersByEmail, old.Email)
	}
	m.users[u.ID] = cloneUser(u)
	m.usersByEmail[u.Email] = m.users[u.ID]
	return nil
}

func (m *MemoryStore) CreateTeam(ctx context.Context, t *model.Team) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if t.ID == "" {
		t.ID = NewID()
	}
	m.teams[t.ID] = cloneTeam(t)
	return nil
}

func (m *MemoryStore) GetTeam(_ context.Context, id string) (*model.Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.teams[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneTeam(t), nil
}

func (m *MemoryStore) ListTeams(context.Context) ([]*model.Team, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.Team, 0, len(m.teams))
	for _, t := range m.teams {
		out = append(out, cloneTeam(t))
	}
	return out, nil
}

func (m *MemoryStore) CreateService(ctx context.Context, s *model.Service) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ID == "" {
		s.ID = NewID()
	}
	if s.IntegrationKey == "" {
		s.IntegrationKey = NewID() + NewID()
	}
	m.services[s.ID] = cloneService(s)
	m.servicesByKey[s.IntegrationKey] = m.services[s.ID]
	return nil
}

func (m *MemoryStore) GetService(_ context.Context, id string) (*model.Service, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.services[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneService(s), nil
}

func (m *MemoryStore) GetServiceByKey(_ context.Context, key string) (*model.Service, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.servicesByKey[key]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneService(s), nil
}

func (m *MemoryStore) ListServices(context.Context) ([]*model.Service, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.Service, 0, len(m.services))
	for _, s := range m.services {
		out = append(out, cloneService(s))
	}
	return out, nil
}

func (m *MemoryStore) CreateSchedule(ctx context.Context, s *model.Schedule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.ID == "" {
		s.ID = NewID()
	}
	m.schedules[s.ID] = cloneSchedule(s)
	return nil
}

func (m *MemoryStore) GetSchedule(_ context.Context, id string) (*model.Schedule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.schedules[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneSchedule(s), nil
}

func (m *MemoryStore) ListSchedules(context.Context) ([]*model.Schedule, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.Schedule, 0, len(m.schedules))
	for _, s := range m.schedules {
		out = append(out, cloneSchedule(s))
	}
	return out, nil
}

func (m *MemoryStore) CreateOverride(ctx context.Context, o *model.Override) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.schedules[o.ScheduleID]; !ok {
		return ErrNotFound
	}
	if o.ID == "" {
		o.ID = NewID()
	}
	c := *o
	m.overrides[o.ScheduleID] = append(m.overrides[o.ScheduleID], &c)
	return nil
}

func (m *MemoryStore) ListOverrides(_ context.Context, scheduleID string) ([]*model.Override, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.Override, 0, len(m.overrides[scheduleID]))
	for _, o := range m.overrides[scheduleID] {
		c := *o
		out = append(out, &c)
	}
	return out, nil
}

func (m *MemoryStore) CreatePolicy(ctx context.Context, p *model.EscalationPolicy) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p.ID == "" {
		p.ID = NewID()
	}
	m.policies[p.ID] = clonePolicy(p)
	return nil
}

func (m *MemoryStore) GetPolicy(_ context.Context, id string) (*model.EscalationPolicy, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.policies[id]
	if !ok {
		return nil, ErrNotFound
	}
	return clonePolicy(p), nil
}

func (m *MemoryStore) ListPolicies(context.Context) ([]*model.EscalationPolicy, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.EscalationPolicy, 0, len(m.policies))
	for _, p := range m.policies {
		out = append(out, clonePolicy(p))
	}
	return out, nil
}

func (m *MemoryStore) CreateAlert(ctx context.Context, a *model.Alert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ID == "" {
		a.ID = NewID()
	}
	m.alerts[a.ID] = cloneAlert(a)
	return nil
}

func (m *MemoryStore) GetAlert(_ context.Context, id string) (*model.Alert, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a, ok := m.alerts[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneAlert(a), nil
}

func (m *MemoryStore) GetOpenAlertByFingerprint(_ context.Context, serviceID, fingerprint string) (*model.Alert, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.alerts {
		if a.ServiceID == serviceID && a.Fingerprint == fingerprint && a.Status == "firing" {
			return cloneAlert(a), nil
		}
	}
	return nil, ErrNotFound
}

func (m *MemoryStore) UpdateAlert(ctx context.Context, a *model.Alert) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.alerts[a.ID]; !ok {
		return ErrNotFound
	}
	m.alerts[a.ID] = cloneAlert(a)
	return nil
}

func (m *MemoryStore) ListAlerts(_ context.Context, serviceID string, limit int) ([]*model.Alert, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*model.Alert{}
	for _, a := range m.alerts {
		if serviceID == "" || a.ServiceID == serviceID {
			out = append(out, cloneAlert(a))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) CreateIncident(ctx context.Context, i *model.Incident) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if i.ID == "" {
		i.ID = NewID()
	}
	m.incidents[i.ID] = cloneIncident(i)
	return nil
}

func (m *MemoryStore) GetIncident(_ context.Context, id string) (*model.Incident, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.incidents[id]
	if !ok {
		return nil, ErrNotFound
	}
	return cloneIncident(i), nil
}

func (m *MemoryStore) ListIncidents(_ context.Context, status string, limit int) ([]*model.Incident, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*model.Incident{}
	for _, i := range m.incidents {
		if status == "" || i.Status == status {
			out = append(out, cloneIncident(i))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (m *MemoryStore) ListOpenIncidents(context.Context) ([]*model.Incident, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*model.Incident{}
	for _, i := range m.incidents {
		if i.Status == model.IncidentTriggered {
			out = append(out, cloneIncident(i))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) UpdateIncident(ctx context.Context, i *model.Incident) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.incidents[i.ID]; !ok {
		return ErrNotFound
	}
	m.incidents[i.ID] = cloneIncident(i)
	return nil
}

func (m *MemoryStore) CreateNotification(ctx context.Context, n *model.Notification) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n.ID == "" {
		n.ID = NewID()
	}
	m.notifications[n.ID] = cloneNotification(n)
	return nil
}

func (m *MemoryStore) UpdateNotification(ctx context.Context, n *model.Notification) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.notifications[n.ID]; !ok {
		return ErrNotFound
	}
	m.notifications[n.ID] = cloneNotification(n)
	return nil
}

func (m *MemoryStore) ListNotifications(_ context.Context, incidentID string) ([]*model.Notification, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []*model.Notification{}
	for _, n := range m.notifications {
		if incidentID == "" || n.IncidentID == incidentID {
			out = append(out, cloneNotification(n))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out, nil
}

func (m *MemoryStore) LogAudit(ctx context.Context, e *model.AuditEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.ID == "" {
		e.ID = NewID()
	}
	c := *e
	m.audit = append(m.audit, &c)
	return nil
}

func (m *MemoryStore) ListAudit(_ context.Context, limit int) ([]*model.AuditEvent, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]*model.AuditEvent, 0, len(m.audit))
	for i := len(m.audit) - 1; i >= 0; i-- {
		c := *m.audit[i]
		out = append(out, &c)
		if limit > 0 && len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (m *MemoryStore) CreateSession(ctx context.Context, s *model.SessionToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := *s
	m.sessions[s.TokenHash] = &c
	return nil
}

func (m *MemoryStore) GetSession(_ context.Context, tokenHash string) (*model.SessionToken, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[tokenHash]
	if !ok {
		return nil, ErrNotFound
	}
	c := *s
	return &c, nil
}

func (m *MemoryStore) DeleteSession(ctx context.Context, tokenHash string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.sessions, tokenHash)
	return nil
}

func (m *MemoryStore) DeleteExpiredSessions(_ context.Context, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, s := range m.sessions {
		if s.ExpiresAt.Before(now) {
			delete(m.sessions, h)
		}
	}
	return nil
}
