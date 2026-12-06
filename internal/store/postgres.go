// Package store — PostgresStore.
//
// The production implementation. All nested structures (rotations, steps,
// labels, member lists) are stored as JSONB; the domain types stay typed
// in Go. The audit table is insert-only by convention here and by grants
// in production (see SECURITY.md).
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
	_ "github.com/lib/pq"
)

// NewPostgresStore opens a connection pool, applies migrations, and
// returns a Store. dsn is a lib/pq connection string.
func NewPostgresStore(ctx context.Context, dsn string) (*PostgresStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.PingContext(ctx); err != nil {
		return nil, err
	}
	if err := Migrate(ctx, db); err != nil {
		return nil, err
	}
	return &PostgresStore{db: db}, nil
}

// PostgresStore is the SQL-backed Store.
type PostgresStore struct {
	db *sql.DB
}

func (p *PostgresStore) Ping(ctx context.Context) error { return p.db.PingContext(ctx) }
func (p *PostgresStore) Close() error                   { return p.db.Close() }

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return b
}

func nullTime(t *time.Time) sql.NullTime {
	if t == nil {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: *t, Valid: true}
}

func fromNullTime(nt sql.NullTime) *time.Time {
	if !nt.Valid {
		return nil
	}
	t := nt.Time
	return &t
}

func mapErr(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// --- Users ---

func (p *PostgresStore) CreateUser(ctx context.Context, u *model.User) error {
	if u.ID == "" {
		u.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO users(id,name,email,phone,role,password_hash,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		u.ID, u.Name, u.Email, u.Phone, u.Role, u.PasswordHash, u.CreatedAt)
	if err != nil {
		return mapUniqueErr(err)
	}
	return nil
}

func (p *PostgresStore) GetUser(ctx context.Context, id string) (*model.User, error) {
	u := &model.User{}
	err := p.db.QueryRowContext(ctx,
		`SELECT id,name,email,phone,role,password_hash,created_at FROM users WHERE id=$1`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.Role, &u.PasswordHash, &u.CreatedAt)
	return u, mapErr(err)
}

func (p *PostgresStore) GetUserByEmail(ctx context.Context, email string) (*model.User, error) {
	u := &model.User{}
	err := p.db.QueryRowContext(ctx,
		`SELECT id,name,email,phone,role,password_hash,created_at FROM users WHERE email=$1`, email).
		Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.Role, &u.PasswordHash, &u.CreatedAt)
	return u, mapErr(err)
}

func (p *PostgresStore) ListUsers(ctx context.Context) ([]*model.User, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT id,name,email,phone,role,password_hash,created_at FROM users ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.User
	for rows.Next() {
		u := &model.User{}
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Phone, &u.Role, &u.PasswordHash, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (p *PostgresStore) UpdateUser(ctx context.Context, u *model.User) error {
	res, err := p.db.ExecContext(ctx,
		`UPDATE users SET name=$2,email=$3,phone=$4,role=$5,password_hash=$6 WHERE id=$1`,
		u.ID, u.Name, u.Email, u.Phone, u.Role, u.PasswordHash)
	if err != nil {
		return mapUniqueErr(err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Teams ---

func (p *PostgresStore) CreateTeam(ctx context.Context, t *model.Team) error {
	if t.ID == "" {
		t.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO teams(id,name,description,member_ids,created_at) VALUES($1,$2,$3,$4,$5)`,
		t.ID, t.Name, t.Description, mustJSON(t.MemberIDs), t.CreatedAt)
	return err
}

func (p *PostgresStore) GetTeam(ctx context.Context, id string) (*model.Team, error) {
	t := &model.Team{}
	var members []byte
	err := p.db.QueryRowContext(ctx,
		`SELECT id,name,description,member_ids,created_at FROM teams WHERE id=$1`, id).
		Scan(&t.ID, &t.Name, &t.Description, &members, &t.CreatedAt)
	if err != nil {
		return nil, mapErr(err)
	}
	if err := json.Unmarshal(members, &t.MemberIDs); err != nil {
		return nil, err
	}
	return t, nil
}

func (p *PostgresStore) ListTeams(ctx context.Context) ([]*model.Team, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT id,name,description,member_ids,created_at FROM teams ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Team
	for rows.Next() {
		t := &model.Team{}
		var members []byte
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &members, &t.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(members, &t.MemberIDs); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// --- Services ---

func (p *PostgresStore) CreateService(ctx context.Context, s *model.Service) error {
	if s.ID == "" {
		s.ID = NewID()
	}
	if s.IntegrationKey == "" {
		s.IntegrationKey = NewID() + NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO services(id,name,description,team_id,escalation_policy_id,integration_key,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		s.ID, s.Name, s.Description, s.TeamID, s.EscalationPolicyID, s.IntegrationKey, s.CreatedAt)
	return mapUniqueErr(err)
}

func scanService(row interface{ Scan(...any) error }) (*model.Service, error) {
	s := &model.Service{}
	err := row.Scan(&s.ID, &s.Name, &s.Description, &s.TeamID, &s.EscalationPolicyID, &s.IntegrationKey, &s.CreatedAt)
	return s, err
}

func (p *PostgresStore) GetService(ctx context.Context, id string) (*model.Service, error) {
	s, err := scanService(p.db.QueryRowContext(ctx,
		`SELECT id,name,description,team_id,escalation_policy_id,integration_key,created_at FROM services WHERE id=$1`, id))
	return s, mapErr(err)
}

func (p *PostgresStore) GetServiceByKey(ctx context.Context, key string) (*model.Service, error) {
	s, err := scanService(p.db.QueryRowContext(ctx,
		`SELECT id,name,description,team_id,escalation_policy_id,integration_key,created_at FROM services WHERE integration_key=$1`, key))
	return s, mapErr(err)
}

func (p *PostgresStore) ListServices(ctx context.Context) ([]*model.Service, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT id,name,description,team_id,escalation_policy_id,integration_key,created_at FROM services ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Service
	for rows.Next() {
		s, err := scanService(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// --- Schedules & overrides ---

func (p *PostgresStore) CreateSchedule(ctx context.Context, s *model.Schedule) error {
	if s.ID == "" {
		s.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO schedules(id,name,timezone,rotations,created_at) VALUES($1,$2,$3,$4,$5)`,
		s.ID, s.Name, s.Timezone, mustJSON(s.Rotations), s.CreatedAt)
	return err
}

func scanSchedule(row interface{ Scan(...any) error }) (*model.Schedule, error) {
	s := &model.Schedule{}
	var rots []byte
	if err := row.Scan(&s.ID, &s.Name, &s.Timezone, &rots, &s.CreatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(rots, &s.Rotations); err != nil {
		return nil, err
	}
	return s, nil
}

func (p *PostgresStore) GetSchedule(ctx context.Context, id string) (*model.Schedule, error) {
	s, err := scanSchedule(p.db.QueryRowContext(ctx,
		`SELECT id,name,timezone,rotations,created_at FROM schedules WHERE id=$1`, id))
	return s, mapErr(err)
}

func (p *PostgresStore) ListSchedules(ctx context.Context) ([]*model.Schedule, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT id,name,timezone,rotations,created_at FROM schedules ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Schedule
	for rows.Next() {
		s, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (p *PostgresStore) CreateOverride(ctx context.Context, o *model.Override) error {
	if o.ID == "" {
		o.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO overrides(id,schedule_id,user_id,start_at,end_at,created_at) VALUES($1,$2,$3,$4,$5,$6)`,
		o.ID, o.ScheduleID, o.UserID, o.Start, o.End, o.CreatedAt)
	return mapErr(err)
}

func (p *PostgresStore) ListOverrides(ctx context.Context, scheduleID string) ([]*model.Override, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT id,schedule_id,user_id,start_at,end_at,created_at FROM overrides WHERE schedule_id=$1 ORDER BY start_at`, scheduleID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Override
	for rows.Next() {
		o := &model.Override{}
		if err := rows.Scan(&o.ID, &o.ScheduleID, &o.UserID, &o.Start, &o.End, &o.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// --- Escalation policies ---

func (p *PostgresStore) CreatePolicy(ctx context.Context, pol *model.EscalationPolicy) error {
	if pol.ID == "" {
		pol.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO escalation_policies(id,name,steps,repeat,created_at) VALUES($1,$2,$3,$4,$5)`,
		pol.ID, pol.Name, mustJSON(pol.Steps), pol.Repeat, pol.CreatedAt)
	return err
}

func scanPolicy(row interface{ Scan(...any) error }) (*model.EscalationPolicy, error) {
	pol := &model.EscalationPolicy{}
	var steps []byte
	if err := row.Scan(&pol.ID, &pol.Name, &steps, &pol.Repeat, &pol.CreatedAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(steps, &pol.Steps); err != nil {
		return nil, err
	}
	return pol, nil
}

func (p *PostgresStore) GetPolicy(ctx context.Context, id string) (*model.EscalationPolicy, error) {
	pol, err := scanPolicy(p.db.QueryRowContext(ctx,
		`SELECT id,name,steps,repeat,created_at FROM escalation_policies WHERE id=$1`, id))
	return pol, mapErr(err)
}

func (p *PostgresStore) ListPolicies(ctx context.Context) ([]*model.EscalationPolicy, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT id,name,steps,repeat,created_at FROM escalation_policies ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.EscalationPolicy
	for rows.Next() {
		pol, err := scanPolicy(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pol)
	}
	return out, rows.Err()
}

// --- Alerts ---

func (p *PostgresStore) CreateAlert(ctx context.Context, a *model.Alert) error {
	if a.ID == "" {
		a.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO alerts(id,service_id,fingerprint,title,summary,severity,status,source,labels,dedup_count,created_at,last_seen_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		a.ID, a.ServiceID, a.Fingerprint, a.Title, a.Summary, a.Severity, a.Status, a.Source, mustJSON(a.Labels), a.DedupCount, a.CreatedAt, a.LastSeenAt)
	return err
}

func scanAlert(row interface{ Scan(...any) error }) (*model.Alert, error) {
	a := &model.Alert{}
	var labels []byte
	if err := row.Scan(&a.ID, &a.ServiceID, &a.Fingerprint, &a.Title, &a.Summary, &a.Severity, &a.Status, &a.Source, &labels, &a.DedupCount, &a.CreatedAt, &a.LastSeenAt); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(labels, &a.Labels); err != nil {
		return nil, err
	}
	return a, nil
}

const alertCols = `id,service_id,fingerprint,title,summary,severity,status,source,labels,dedup_count,created_at,last_seen_at`

func (p *PostgresStore) GetAlert(ctx context.Context, id string) (*model.Alert, error) {
	a, err := scanAlert(p.db.QueryRowContext(ctx,
		`SELECT `+alertCols+` FROM alerts WHERE id=$1`, id))
	return a, mapErr(err)
}

func (p *PostgresStore) GetOpenAlertByFingerprint(ctx context.Context, serviceID, fingerprint string) (*model.Alert, error) {
	a, err := scanAlert(p.db.QueryRowContext(ctx,
		`SELECT `+alertCols+` FROM alerts WHERE service_id=$1 AND fingerprint=$2 AND status='firing' ORDER BY created_at DESC LIMIT 1`, serviceID, fingerprint))
	return a, mapErr(err)
}

func (p *PostgresStore) UpdateAlert(ctx context.Context, a *model.Alert) error {
	res, err := p.db.ExecContext(ctx,
		`UPDATE alerts SET title=$2,summary=$3,severity=$4,status=$5,source=$6,labels=$7,dedup_count=$8,last_seen_at=$9 WHERE id=$1`,
		a.ID, a.Title, a.Summary, a.Severity, a.Status, a.Source, mustJSON(a.Labels), a.DedupCount, a.LastSeenAt)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PostgresStore) ListAlerts(ctx context.Context, serviceID string, limit int) ([]*model.Alert, error) {
	var rows *sql.Rows
	var err error
	if serviceID == "" {
		rows, err = p.db.QueryContext(ctx, `SELECT `+alertCols+` FROM alerts ORDER BY created_at DESC LIMIT $1`, limitOrDefault(limit))
	} else {
		rows, err = p.db.QueryContext(ctx, `SELECT `+alertCols+` FROM alerts WHERE service_id=$1 ORDER BY created_at DESC LIMIT $2`, serviceID, limitOrDefault(limit))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Alert
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// --- Incidents ---

func (p *PostgresStore) CreateIncident(ctx context.Context, i *model.Incident) error {
	if i.ID == "" {
		i.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO incidents(id,service_id,alert_id,title,severity,status,assigned_user_id,escalation_step,escalations_run,next_escalation_at,created_at,acked_at,acked_by,resolved_at,resolved_by,occurrences) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		i.ID, i.ServiceID, i.AlertID, i.Title, i.Severity, i.Status, i.AssignedUserID, i.EscalationStep, i.EscalationsRun, nullTime(i.NextEscalationAt), i.CreatedAt, nullTime(i.AckedAt), i.AckedBy, nullTime(i.ResolvedAt), i.ResolvedBy, i.Occurrences)
	return err
}

func scanIncident(row interface{ Scan(...any) error }) (*model.Incident, error) {
	i := &model.Incident{}
	var next, acked, resolved sql.NullTime
	if err := row.Scan(&i.ID, &i.ServiceID, &i.AlertID, &i.Title, &i.Severity, &i.Status, &i.AssignedUserID, &i.EscalationStep, &i.EscalationsRun, &next, &i.CreatedAt, &acked, &i.AckedBy, &resolved, &i.ResolvedBy, &i.Occurrences); err != nil {
		return nil, err
	}
	i.NextEscalationAt = fromNullTime(next)
	i.AckedAt = fromNullTime(acked)
	i.ResolvedAt = fromNullTime(resolved)
	return i, nil
}

const incidentCols = `id,service_id,alert_id,title,severity,status,assigned_user_id,escalation_step,escalations_run,next_escalation_at,created_at,acked_at,acked_by,resolved_at,resolved_by,occurrences`

func (p *PostgresStore) GetIncident(ctx context.Context, id string) (*model.Incident, error) {
	i, err := scanIncident(p.db.QueryRowContext(ctx,
		`SELECT `+incidentCols+` FROM incidents WHERE id=$1`, id))
	return i, mapErr(err)
}

func (p *PostgresStore) ListIncidents(ctx context.Context, status string, limit int) ([]*model.Incident, error) {
	var rows *sql.Rows
	var err error
	if status == "" {
		rows, err = p.db.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents ORDER BY created_at DESC LIMIT $1`, limitOrDefault(limit))
	} else {
		rows, err = p.db.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE status=$1 ORDER BY created_at DESC LIMIT $2`, status, limitOrDefault(limit))
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Incident
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (p *PostgresStore) ListOpenIncidents(ctx context.Context) ([]*model.Incident, error) {
	rows, err := p.db.QueryContext(ctx, `SELECT `+incidentCols+` FROM incidents WHERE status='triggered' ORDER BY created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Incident
	for rows.Next() {
		i, err := scanIncident(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (p *PostgresStore) UpdateIncident(ctx context.Context, i *model.Incident) error {
	res, err := p.db.ExecContext(ctx,
		`UPDATE incidents SET service_id=$2,alert_id=$3,title=$4,severity=$5,status=$6,assigned_user_id=$7,escalation_step=$8,escalations_run=$9,next_escalation_at=$10,acked_at=$11,acked_by=$12,resolved_at=$13,resolved_by=$14,occurrences=$15 WHERE id=$1`,
		i.ID, i.ServiceID, i.AlertID, i.Title, i.Severity, i.Status, i.AssignedUserID, i.EscalationStep, i.EscalationsRun, nullTime(i.NextEscalationAt), nullTime(i.AckedAt), i.AckedBy, nullTime(i.ResolvedAt), i.ResolvedBy, i.Occurrences)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Notifications ---

func (p *PostgresStore) CreateNotification(ctx context.Context, n *model.Notification) error {
	if n.ID == "" {
		n.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO notifications(id,incident_id,user_id,channel,address,status,error,created_at,sent_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		n.ID, n.IncidentID, n.UserID, n.Channel, n.Address, n.Status, n.Error, n.CreatedAt, nullTime(n.SentAt))
	return err
}

func (p *PostgresStore) UpdateNotification(ctx context.Context, n *model.Notification) error {
	res, err := p.db.ExecContext(ctx,
		`UPDATE notifications SET status=$2,error=$3,sent_at=$4 WHERE id=$1`,
		n.ID, n.Status, n.Error, nullTime(n.SentAt))
	if err != nil {
		return err
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (p *PostgresStore) ListNotifications(ctx context.Context, incidentID string) ([]*model.Notification, error) {
	var rows *sql.Rows
	var err error
	if incidentID == "" {
		rows, err = p.db.QueryContext(ctx, `SELECT id,incident_id,user_id,channel,address,status,error,created_at,sent_at FROM notifications ORDER BY created_at LIMIT 200`)
	} else {
		rows, err = p.db.QueryContext(ctx, `SELECT id,incident_id,user_id,channel,address,status,error,created_at,sent_at FROM notifications WHERE incident_id=$1 ORDER BY created_at`, incidentID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.Notification
	for rows.Next() {
		n := &model.Notification{}
		var sent sql.NullTime
		if err := rows.Scan(&n.ID, &n.IncidentID, &n.UserID, &n.Channel, &n.Address, &n.Status, &n.Error, &n.CreatedAt, &sent); err != nil {
			return nil, err
		}
		n.SentAt = fromNullTime(sent)
		out = append(out, n)
	}
	return out, rows.Err()
}

// --- Audit ---

func (p *PostgresStore) LogAudit(ctx context.Context, e *model.AuditEvent) error {
	if e.ID == "" {
		e.ID = NewID()
	}
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO audit_events(id,actor,action,entity_type,entity_id,detail,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		e.ID, e.Actor, e.Action, e.EntityType, e.EntityID, e.Detail, e.CreatedAt)
	return err
}

func (p *PostgresStore) ListAudit(ctx context.Context, limit int) ([]*model.AuditEvent, error) {
	rows, err := p.db.QueryContext(ctx,
		`SELECT id,actor,action,entity_type,entity_id,detail,created_at FROM audit_events ORDER BY created_at DESC LIMIT $1`, limitOrDefault(limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.AuditEvent
	for rows.Next() {
		e := &model.AuditEvent{}
		if err := rows.Scan(&e.ID, &e.Actor, &e.Action, &e.EntityType, &e.EntityID, &e.Detail, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// --- Sessions ---

func (p *PostgresStore) CreateSession(ctx context.Context, s *model.SessionToken) error {
	_, err := p.db.ExecContext(ctx,
		`INSERT INTO sessions(token_hash,user_id,expires_at,created_at) VALUES($1,$2,$3,$4)`,
		s.TokenHash, s.UserID, s.ExpiresAt, s.CreatedAt)
	return err
}

func (p *PostgresStore) GetSession(ctx context.Context, tokenHash string) (*model.SessionToken, error) {
	s := &model.SessionToken{}
	err := p.db.QueryRowContext(ctx,
		`SELECT token_hash,user_id,expires_at,created_at FROM sessions WHERE token_hash=$1`, tokenHash).
		Scan(&s.TokenHash, &s.UserID, &s.ExpiresAt, &s.CreatedAt)
	return s, mapErr(err)
}

func (p *PostgresStore) DeleteSession(ctx context.Context, tokenHash string) error {
	_, err := p.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash=$1`, tokenHash)
	return err
}

func (p *PostgresStore) DeleteExpiredSessions(ctx context.Context, now time.Time) error {
	_, err := p.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < $1`, now)
	return err
}

func limitOrDefault(limit int) int {
	if limit <= 0 {
		return 100
	}
	return limit
}

// mapUniqueErr converts a Postgres unique-violation into ErrConflict.
// lib/pq reports it as "duplicate key value violates unique constraint".
func mapUniqueErr(err error) error {
	if err != nil && strings.Contains(err.Error(), "duplicate key value") {
		return ErrConflict
	}
	return err
}
