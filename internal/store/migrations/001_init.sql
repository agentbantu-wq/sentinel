-- Sentinel schema, migration 001.
-- PostgreSQL 16+. JSONB is used for nested structures (rotations, steps,
-- labels) so the schema stays small while the domain types stay typed in Go.
-- All tables carry created_at with UTC timestamps.

CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    name          TEXT NOT NULL,
    email         TEXT NOT NULL UNIQUE,
    phone         TEXT NOT NULL DEFAULT '',
    role          TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    password_hash TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS teams (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    member_ids  JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS services (
    id                   TEXT PRIMARY KEY,
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    team_id              TEXT NOT NULL DEFAULT '',
    escalation_policy_id TEXT NOT NULL,
    integration_key      TEXT NOT NULL UNIQUE,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS schedules (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    timezone   TEXT NOT NULL DEFAULT 'UTC',
    rotations  JSONB NOT NULL DEFAULT '[]'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS overrides (
    id          TEXT PRIMARY KEY,
    schedule_id TEXT NOT NULL REFERENCES schedules(id),
    user_id     TEXT NOT NULL,
    start_at    TIMESTAMPTZ NOT NULL,
    end_at      TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_overrides_schedule ON overrides(schedule_id, start_at, end_at);

CREATE TABLE IF NOT EXISTS escalation_policies (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    steps      JSONB NOT NULL DEFAULT '[]'::jsonb,
    repeat     INT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS alerts (
    id          TEXT PRIMARY KEY,
    service_id  TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    title       TEXT NOT NULL,
    summary     TEXT NOT NULL DEFAULT '',
    severity    TEXT NOT NULL CHECK (severity IN ('critical', 'warning', 'info')),
    status      TEXT NOT NULL CHECK (status IN ('firing', 'resolved')),
    source      TEXT NOT NULL DEFAULT '',
    labels      JSONB NOT NULL DEFAULT '{}'::jsonb,
    dedup_count INT NOT NULL DEFAULT 1,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_alerts_fingerprint ON alerts(service_id, fingerprint, status);

CREATE TABLE IF NOT EXISTS incidents (
    id                 TEXT PRIMARY KEY,
    service_id         TEXT NOT NULL,
    alert_id           TEXT NOT NULL,
    title              TEXT NOT NULL,
    severity           TEXT NOT NULL CHECK (severity IN ('critical', 'warning', 'info')),
    status             TEXT NOT NULL CHECK (status IN ('triggered', 'acknowledged', 'resolved')),
    assigned_user_id   TEXT NOT NULL DEFAULT '',
    escalation_step    INT NOT NULL DEFAULT 0,
    escalations_run    INT NOT NULL DEFAULT 0,
    next_escalation_at TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    acked_at           TIMESTAMPTZ,
    acked_by           TEXT NOT NULL DEFAULT '',
    resolved_at        TIMESTAMPTZ,
    resolved_by        TEXT NOT NULL DEFAULT '',
    occurrences        INT NOT NULL DEFAULT 1
);
CREATE INDEX IF NOT EXISTS idx_incidents_status ON incidents(status, created_at);

CREATE TABLE IF NOT EXISTS notifications (
    id          TEXT PRIMARY KEY,
    incident_id TEXT NOT NULL,
    user_id     TEXT NOT NULL,
    channel     TEXT NOT NULL,
    address     TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL CHECK (status IN ('queued', 'sent', 'failed')),
    error       TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    sent_at     TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_notifications_incident ON notifications(incident_id, created_at);

-- Audit log is append-only by design. No UPDATE/DELETE grants are issued
-- to the application role for this table in production deployments;
-- see SECURITY.md.
CREATE TABLE IF NOT EXISTS audit_events (
    id          TEXT PRIMARY KEY,
    actor       TEXT NOT NULL,
    action      TEXT NOT NULL,
    entity_type TEXT NOT NULL,
    entity_id   TEXT NOT NULL,
    detail      TEXT NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_events(created_at DESC);

CREATE TABLE IF NOT EXISTS sessions (
    token_hash TEXT PRIMARY KEY,
    user_id    TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS schema_migrations (
    version INT PRIMARY KEY,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
INSERT INTO schema_migrations (version) VALUES (1) ON CONFLICT DO NOTHING;
