# Security

## Reporting

Report vulnerabilities by opening a GitHub issue with the `security`
label, or by email to the maintainer (see CITATION.cff). Do not open a
public issue with exploit details before a fix is available.

## Authentication & sessions

- Passwords are bcrypt-hashed (cost 12). Plaintext passwords are never
  stored or logged.
- Login returns a random 256-bit bearer token; only its SHA-256 hash is
  stored. Tokens expire after 24 hours.
- The bootstrap admin password is generated randomly and printed once
  at first startup unless `SENTINEL_ADMIN_PASSWORD` is set. Change it
  after first login.
- OIDC/SAML SSO is Milestone 5. Until then, local auth is the only
  path; there is no backdoor account.

## Authorization

- `admin` role is required to create users. All other writes require a
  valid session token.
- Ingestion uses per-service integration keys (`X-Sentinel-Key`). A key
  can only file alerts for its own service. Rotate a key by
  regenerating the service (M1: delete and recreate the service; key
  rotation API is Milestone 2).

## Secrets

- Integration keys, SMTP credentials and the admin password are
  environment variables. Never commit `.env`.
- Secrets are not logged. The web UI shows only the first 12 characters
  of an integration key.

## Data protection

- The audit log is append-only: the application issues no UPDATE or
  DELETE against `audit_events`, and production deployments should
  revoke those grants from the application role.
- TLS termination is the operator's responsibility (reverse proxy or
  ingress). The server listens on plain HTTP on `SENTINEL_ADDR`.
- Database credentials come from `SENTINEL_DATABASE_URL`; use a
  least-privilege database user in production.

## AI safety (Milestone 3+)

- Agents are read-only by default and operate through bounded,
  permission-controlled tools.
- Every hypothesis must carry evidence (source, timestamp, resource,
  confidence). A finding without evidence is not a finding.
- Autonomous remediation requires human approval, dry-run mode,
  blast-radius assessment, idempotency and rollback procedures.
- No unrestricted shell access or unrestricted production modification,
  ever. See ADR-0002 and ADR-0004.

## Known limitations (M1)

- No rate limiting on login or ingestion yet (Milestone 2).
- No CSRF protection on the static UI's API calls beyond the bearer
  token (the UI is same-origin; hardening is Milestone 2).
- The memory store keeps everything in RAM with no persistence.
- Session tokens are bearer tokens: treat them like passwords.
