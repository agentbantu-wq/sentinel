// Package store defines the persistence boundary for Sentinel.
//
// Every database access in the server goes through the Store interface, so
// the escalation, scheduling and alert logic never touches SQL directly.
// Two implementations exist: MemoryStore (tests and single-node dev) and
// PostgresStore (production). The interface is deliberately boring CRUD —
// all paging, rotation and dedup decisions live in the domain packages,
// not in SQL.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
)

// ErrNotFound is returned when a requested entity does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned on unique-constraint violations (e.g. duplicate email).
var ErrConflict = errors.New("conflict")

// Store is the full persistence contract.
type Store interface {
	// Users
	CreateUser(ctx context.Context, u *model.User) error
	GetUser(ctx context.Context, id string) (*model.User, error)
	GetUserByEmail(ctx context.Context, email string) (*model.User, error)
	ListUsers(ctx context.Context) ([]*model.User, error)
	UpdateUser(ctx context.Context, u *model.User) error

	// Teams
	CreateTeam(ctx context.Context, t *model.Team) error
	GetTeam(ctx context.Context, id string) (*model.Team, error)
	ListTeams(ctx context.Context) ([]*model.Team, error)

	// Services
	CreateService(ctx context.Context, s *model.Service) error
	GetService(ctx context.Context, id string) (*model.Service, error)
	GetServiceByKey(ctx context.Context, key string) (*model.Service, error)
	ListServices(ctx context.Context) ([]*model.Service, error)

	// Schedules & overrides
	CreateSchedule(ctx context.Context, s *model.Schedule) error
	GetSchedule(ctx context.Context, id string) (*model.Schedule, error)
	ListSchedules(ctx context.Context) ([]*model.Schedule, error)
	CreateOverride(ctx context.Context, o *model.Override) error
	ListOverrides(ctx context.Context, scheduleID string) ([]*model.Override, error)

	// Escalation policies
	CreatePolicy(ctx context.Context, p *model.EscalationPolicy) error
	GetPolicy(ctx context.Context, id string) (*model.EscalationPolicy, error)
	ListPolicies(ctx context.Context) ([]*model.EscalationPolicy, error)

	// Alerts
	CreateAlert(ctx context.Context, a *model.Alert) error
	GetAlert(ctx context.Context, id string) (*model.Alert, error)
	GetOpenAlertByFingerprint(ctx context.Context, serviceID, fingerprint string) (*model.Alert, error)
	UpdateAlert(ctx context.Context, a *model.Alert) error
	ListAlerts(ctx context.Context, serviceID string, limit int) ([]*model.Alert, error)

	// Incidents
	CreateIncident(ctx context.Context, i *model.Incident) error
	GetIncident(ctx context.Context, id string) (*model.Incident, error)
	ListIncidents(ctx context.Context, status string, limit int) ([]*model.Incident, error)
	ListOpenIncidents(ctx context.Context) ([]*model.Incident, error)
	UpdateIncident(ctx context.Context, i *model.Incident) error

	// Notifications
	CreateNotification(ctx context.Context, n *model.Notification) error
	UpdateNotification(ctx context.Context, n *model.Notification) error
	ListNotifications(ctx context.Context, incidentID string) ([]*model.Notification, error)

	// Audit (append-only)
	LogAudit(ctx context.Context, e *model.AuditEvent) error
	ListAudit(ctx context.Context, limit int) ([]*model.AuditEvent, error)

	// Sessions
	CreateSession(ctx context.Context, s *model.SessionToken) error
	GetSession(ctx context.Context, tokenHash string) (*model.SessionToken, error)
	DeleteSession(ctx context.Context, tokenHash string) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) error

	// Ping verifies the store is reachable.
	Ping(ctx context.Context) error
	// Close releases resources.
	Close() error
}
