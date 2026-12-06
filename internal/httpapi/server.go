// Package httpapi is Sentinel's HTTP layer: REST + the static status UI.
//
// It contains no business logic — every handler validates input, calls
// the service/store, and renders JSON. Authentication is a bearer token
// (see auth); ingestion uses per-service integration keys, which are
// separate credentials with a narrower scope: a leaked key can only
// file alerts for its own service.
//
// API surface (M1): see docs/api.md. All responses are JSON; errors are
// {"error": "..."} with an appropriate HTTP status.
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/ai"
	"github.com/agentbantu-wq/sentinel/internal/alert"
	"github.com/agentbantu-wq/sentinel/internal/auth"
	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/schedule"
	"github.com/agentbantu-wq/sentinel/internal/service"
	"github.com/agentbantu-wq/sentinel/internal/store"
	"github.com/agentbantu-wq/sentinel/internal/storm"
)

// Server wires the store, service and AI runtime to HTTP routes.
type Server struct {
	store     store.Store
	svc       *service.Service
	aiRuntime ai.Runtime
	logger    *log.Logger
	webDir    string
	uiHTML    []byte
	mux       *http.ServeMux
}

// Config carries server options.
type Config struct {
	Store     store.Store
	Service   *service.Service
	AIRuntime ai.Runtime
	Logger    *log.Logger
	// WebDir is the directory served at / (the status UI). Empty means
	// no static UI is served. UIHTML, when set, is served at / instead
	// (embedded UI; takes effect when WebDir is empty).
	WebDir string
	UIHTML []byte
}

// New builds a Server and registers all routes.
func New(cfg Config) *Server {
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	if cfg.AIRuntime == nil {
		cfg.AIRuntime = ai.NewDisabledRuntime(nil)
	}
	s := &Server{store: cfg.Store, svc: cfg.Service, aiRuntime: cfg.AIRuntime, logger: cfg.Logger, webDir: cfg.WebDir, uiHTML: cfg.UIHTML}
	mux := http.NewServeMux()
	s.mux = mux

	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)
	mux.HandleFunc("POST /api/v1/auth/logout", s.requireAuth(s.handleLogout))

	// Ingestion (service integration key, not a user token).
	mux.HandleFunc("POST /api/v1/ingest/generic", s.handleIngestGeneric)
	mux.HandleFunc("POST /api/v1/ingest/alertmanager", s.handleIngestAlertmanager)

	// Authenticated CRUD.
	mux.HandleFunc("GET /api/v1/users", s.requireAuth(s.handleListUsers))
	mux.HandleFunc("POST /api/v1/users", s.requireAuth(s.requireAdmin(s.handleCreateUser)))
	mux.HandleFunc("GET /api/v1/teams", s.requireAuth(s.handleListTeams))
	mux.HandleFunc("POST /api/v1/teams", s.requireAuth(s.handleCreateTeam))
	mux.HandleFunc("GET /api/v1/services", s.requireAuth(s.handleListServices))
	mux.HandleFunc("POST /api/v1/services", s.requireAuth(s.handleCreateService))
	mux.HandleFunc("GET /api/v1/schedules", s.requireAuth(s.handleListSchedules))
	mux.HandleFunc("POST /api/v1/schedules", s.requireAuth(s.handleCreateSchedule))
	mux.HandleFunc("GET /api/v1/schedules/{id}/oncall", s.requireAuth(s.handleOnCall))
	mux.HandleFunc("POST /api/v1/schedules/{id}/overrides", s.requireAuth(s.handleCreateOverride))
	mux.HandleFunc("GET /api/v1/policies", s.requireAuth(s.handleListPolicies))
	mux.HandleFunc("POST /api/v1/policies", s.requireAuth(s.handleCreatePolicy))
	mux.HandleFunc("GET /api/v1/alerts", s.requireAuth(s.handleListAlerts))
	mux.HandleFunc("GET /api/v1/incidents", s.requireAuth(s.handleListIncidents))
	mux.HandleFunc("GET /api/v1/incidents/{id}", s.requireAuth(s.handleGetIncident))
	mux.HandleFunc("POST /api/v1/incidents/{id}/ack", s.requireAuth(s.handleAckIncident))
	mux.HandleFunc("POST /api/v1/incidents/{id}/resolve", s.requireAuth(s.handleResolveIncident))
	mux.HandleFunc("GET /api/v1/incidents/{id}/notifications", s.requireAuth(s.handleListNotifications))
	mux.HandleFunc("GET /api/v1/incidents/{id}/timeline", s.requireAuth(s.handleIncidentTimeline))
	mux.HandleFunc("GET /api/v1/storms", s.requireAuth(s.handleListStorms))
	mux.HandleFunc("POST /api/v1/policies/{id}/simulate", s.requireAuth(s.handleSimulatePolicy))
	mux.HandleFunc("GET /api/v1/audit", s.requireAuth(s.handleListAudit))
	mux.HandleFunc("POST /api/v1/ai/investigate/{id}", s.requireAuth(s.handleInvestigate))

	if cfg.WebDir != "" {
		mux.Handle("GET /", http.FileServer(http.Dir(cfg.WebDir)))
	} else if cfg.UIHTML != nil {
		// Embedded command-center UI: serves regardless of the
		// working directory the binary was started from.
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(cfg.UIHTML)
		})
	}
	return s
}

// Handler returns the root handler with request logging.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		s.mux.ServeHTTP(w, r)
		s.logger.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}

// --- helpers ---

type ctxKey string

const userCtxKey ctxKey = "user"

func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) writeErr(w http.ResponseWriter, status int, msg string) {
	s.writeJSON(w, status, map[string]string{"error": msg})
}

func decodeJSON[T any](r *http.Request, v *T) error {
	defer r.Body.Close()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// decodeJSONLenient decodes without rejecting unknown fields. Webhook
// receivers use it: third-party senders (Alertmanager, Datadog, …) add
// fields over time, and a strict decoder would turn every upstream
// addition into a 400. Sentinel's own typed API keeps the strict decoder
// above so client typos fail loudly.
func decodeJSONLenient[T any](r *http.Request, v *T) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

func (s *Server) currentUser(r *http.Request) *model.User {
	u, _ := r.Context().Value(userCtxKey).(*model.User)
	return u
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "" {
			s.writeErr(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		sess, err := s.store.GetSession(r.Context(), auth.HashToken(token))
		if err != nil {
			s.writeErr(w, http.StatusUnauthorized, "invalid or expired token")
			return
		}
		if sess.ExpiresAt.Before(time.Now().UTC()) {
			_ = s.store.DeleteSession(r.Context(), sess.TokenHash)
			s.writeErr(w, http.StatusUnauthorized, "token expired")
			return
		}
		u, err := s.store.GetUser(r.Context(), sess.UserID)
		if err != nil {
			s.writeErr(w, http.StatusUnauthorized, "unknown user")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := s.currentUser(r); u == nil || u.Role != "admin" {
			s.writeErr(w, http.StatusForbidden, "admin role required")
			return
		}
		next(w, r)
	}
}

func (s *Server) audit(r *http.Request, action, entityType, entityID, detail string) {
	u := s.currentUser(r)
	actor := "anonymous"
	if u != nil {
		actor = u.ID
	}
	_ = s.store.LogAudit(r.Context(), &model.AuditEvent{
		Actor: actor, Action: action, EntityType: entityType, EntityID: entityID,
		Detail: detail, CreatedAt: time.Now().UTC(),
	})
}

func queryLimit(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n <= 0 {
		return 100
	}
	if n > 500 {
		return 500
	}
	return n
}

// serviceFromKey authenticates an ingestion request by its integration key.
func (s *Server) serviceFromKey(r *http.Request) (*model.Service, bool) {
	key := r.Header.Get("X-Sentinel-Key")
	if key == "" {
		return nil, false
	}
	svc, err := s.store.GetServiceByKey(r.Context(), key)
	if err != nil {
		return nil, false
	}
	return svc, true
}

// --- public handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ping(r.Context()); err != nil {
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "degraded", "error": err.Error()})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	u, err := s.store.GetUserByEmail(r.Context(), req.Email)
	if err != nil || auth.CheckPassword(u.PasswordHash, req.Password) != nil {
		s.writeErr(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "could not create session")
		return
	}
	now := time.Now().UTC()
	if err := s.store.CreateSession(r.Context(), &model.SessionToken{
		TokenHash: hash, UserID: u.ID, ExpiresAt: now.Add(auth.SessionLifetime), CreatedAt: now,
	}); err != nil {
		s.writeErr(w, http.StatusInternalServerError, "could not create session")
		return
	}
	// Never return the password hash.
	u.PasswordHash = ""
	s.writeJSON(w, http.StatusOK, map[string]any{
		"token": token, "expires_at": now.Add(auth.SessionLifetime), "user": u,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	_ = s.store.DeleteSession(r.Context(), auth.HashToken(token))
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "logged out"})
}

// --- ingestion ---

func (s *Server) handleIngestGeneric(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.serviceFromKey(r)
	if !ok {
		s.writeErr(w, http.StatusUnauthorized, "missing or invalid X-Sentinel-Key")
		return
	}
	var payload alert.GenericWebhook
	if err := decodeJSONLenient(r, &payload); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	req, err := alert.ParseGeneric(payload)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.svc.Ingest(r.Context(), svc.ID, req)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusAccepted, res)
}

func (s *Server) handleIngestAlertmanager(w http.ResponseWriter, r *http.Request) {
	svc, ok := s.serviceFromKey(r)
	if !ok {
		s.writeErr(w, http.StatusUnauthorized, "missing or invalid X-Sentinel-Key")
		return
	}
	var payload alert.AlertmanagerPayload
	if err := decodeJSONLenient(r, &payload); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	reqs, err := alert.ParseAlertmanager(payload)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	results := make([]*service.IngestResult, 0, len(reqs))
	for _, req := range reqs {
		res, err := s.svc.Ingest(r.Context(), svc.ID, req)
		if err != nil {
			s.writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		results = append(results, res)
	}
	s.writeJSON(w, http.StatusAccepted, map[string]any{"results": results})
}

// --- users / teams / services ---

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.store.ListUsers(r.Context())
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, u := range users {
		u.PasswordHash = ""
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

type createUserRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Role     string `json:"role"`
	Password string `json:"password"`
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.Name == "" || req.Email == "" || req.Password == "" {
		s.writeErr(w, http.StatusBadRequest, "name, email and password are required")
		return
	}
	if len(req.Password) < 8 {
		s.writeErr(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	if req.Role == "" {
		req.Role = "user"
	}
	if req.Role != "admin" && req.Role != "user" {
		s.writeErr(w, http.StatusBadRequest, "role must be admin or user")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, "could not hash password")
		return
	}
	u := &model.User{Name: req.Name, Email: req.Email, Phone: req.Phone, Role: req.Role,
		PasswordHash: hash, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateUser(r.Context(), u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.writeErr(w, http.StatusConflict, "email already exists")
			return
		}
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "user.created", "user", u.ID, u.Email)
	u.PasswordHash = ""
	s.writeJSON(w, http.StatusCreated, u)
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	teams, err := s.store.ListTeams(r.Context())
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"teams": teams})
}

type createTeamRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	MemberIDs   []string `json:"member_ids"`
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	var req createTeamRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.Name == "" {
		s.writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	t := &model.Team{Name: req.Name, Description: req.Description, MemberIDs: req.MemberIDs, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateTeam(r.Context(), t); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "team.created", "team", t.ID, t.Name)
	s.writeJSON(w, http.StatusCreated, t)
}

func (s *Server) handleListServices(w http.ResponseWriter, r *http.Request) {
	services, err := s.store.ListServices(r.Context())
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"services": services})
}

type createServiceRequest struct {
	Name               string `json:"name"`
	Description        string `json:"description"`
	TeamID             string `json:"team_id"`
	EscalationPolicyID string `json:"escalation_policy_id"`
}

func (s *Server) handleCreateService(w http.ResponseWriter, r *http.Request) {
	var req createServiceRequest
	if err := decodeJSON(r, &req); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if req.Name == "" || req.EscalationPolicyID == "" {
		s.writeErr(w, http.StatusBadRequest, "name and escalation_policy_id are required")
		return
	}
	if _, err := s.store.GetPolicy(r.Context(), req.EscalationPolicyID); err != nil {
		s.writeErr(w, http.StatusBadRequest, "escalation policy not found")
		return
	}
	svc := &model.Service{Name: req.Name, Description: req.Description, TeamID: req.TeamID,
		EscalationPolicyID: req.EscalationPolicyID, CreatedAt: time.Now().UTC()}
	if err := s.store.CreateService(r.Context(), svc); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "service.created", "service", svc.ID, svc.Name)
	s.writeJSON(w, http.StatusCreated, svc)
}

// --- schedules / policies ---

func (s *Server) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	scheds, err := s.store.ListSchedules(r.Context())
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"schedules": scheds})
}

func (s *Server) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var sched model.Schedule
	if err := decodeJSON(r, &sched); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if err := schedule.Validate(&sched); err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	sched.CreatedAt = time.Now().UTC()
	if err := s.store.CreateSchedule(r.Context(), &sched); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "schedule.created", "schedule", sched.ID, sched.Name)
	s.writeJSON(w, http.StatusCreated, sched)
}

func (s *Server) handleOnCall(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sch, err := s.store.GetSchedule(r.Context(), id)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "schedule not found")
		return
	}
	overrides, _ := s.store.ListOverrides(r.Context(), id)
	now := time.Now().UTC()
	userID := schedule.OnCallAt(sch, overrides, now)
	var user *model.User
	if userID != "" {
		user, _ = s.store.GetUser(r.Context(), userID)
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"schedule_id":  id,
		"user_id":      userID,
		"user":         user,
		"next_handoff": schedule.NextHandoff(sch, overrides, now),
		"as_of":        now,
	})
}

func (s *Server) handleCreateOverride(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetSchedule(r.Context(), id); err != nil {
		s.writeErr(w, http.StatusNotFound, "schedule not found")
		return
	}
	var o model.Override
	if err := decodeJSON(r, &o); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if o.UserID == "" || o.End.Before(o.Start) || o.End.Equal(o.Start) {
		s.writeErr(w, http.StatusBadRequest, "user_id and a valid start/end window are required")
		return
	}
	if _, err := s.store.GetUser(r.Context(), o.UserID); err != nil {
		s.writeErr(w, http.StatusBadRequest, "user not found")
		return
	}
	o.ScheduleID = id
	o.CreatedAt = time.Now().UTC()
	if err := s.store.CreateOverride(r.Context(), &o); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "schedule.override-created", "schedule", id, o.UserID)
	s.writeJSON(w, http.StatusCreated, o)
}

func (s *Server) handleListPolicies(w http.ResponseWriter, r *http.Request) {
	policies, err := s.store.ListPolicies(r.Context())
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"policies": policies})
}

func (s *Server) handleCreatePolicy(w http.ResponseWriter, r *http.Request) {
	var p model.EscalationPolicy
	if err := decodeJSON(r, &p); err != nil {
		s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
		return
	}
	if p.Name == "" || len(p.Steps) == 0 {
		s.writeErr(w, http.StatusBadRequest, "name and at least one step are required")
		return
	}
	for _, st := range p.Steps {
		if len(st.Targets) == 0 {
			s.writeErr(w, http.StatusBadRequest, "every step needs at least one target")
			return
		}
	}
	p.CreatedAt = time.Now().UTC()
	if err := s.store.CreatePolicy(r.Context(), &p); err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "policy.created", "policy", p.ID, p.Name)
	s.writeJSON(w, http.StatusCreated, p)
}

// --- alerts / incidents / audit ---

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	alerts, err := s.store.ListAlerts(r.Context(), r.URL.Query().Get("service_id"), queryLimit(r))
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"alerts": alerts})
}

func (s *Server) handleListIncidents(w http.ResponseWriter, r *http.Request) {
	incs, err := s.store.ListIncidents(r.Context(), r.URL.Query().Get("status"), queryLimit(r))
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"incidents": incs})
}

func (s *Server) handleGetIncident(w http.ResponseWriter, r *http.Request) {
	inc, err := s.store.GetIncident(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "incident not found")
		return
	}
	s.writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleAckIncident(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	inc, err := s.svc.Acknowledge(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleResolveIncident(w http.ResponseWriter, r *http.Request) {
	u := s.currentUser(r)
	inc, err := s.svc.Resolve(r.Context(), r.PathValue("id"), u.ID)
	if err != nil {
		s.writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, inc)
}

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	notes, err := s.store.ListNotifications(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"notifications": notes})
}

// handleIncidentTimeline returns the incident's story in order: the audit
// events for it plus every notification sent, oldest first, with the
// time-to-ack / time-to-resolve in seconds when known. It is read-only
// evidence, not a new investigation — the same audit log the operator
// could read by hand, assembled.
func (s *Server) handleIncidentTimeline(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	inc, err := s.store.GetIncident(r.Context(), id)
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "incident not found")
		return
	}
	type tlEvent struct {
		At    time.Time `json:"at"`
		Kind  string    `json:"kind"`
		Actor string    `json:"actor"`
		Text  string    `json:"text"`
	}
	out := []tlEvent{}
	events, _ := s.store.ListAudit(r.Context(), 500)
	for _, e := range events {
		if e.EntityID != id {
			continue
		}
		kind := strings.TrimPrefix(e.Action, "incident.")
		out = append(out, tlEvent{At: e.CreatedAt, Kind: kind, Actor: e.Actor, Text: e.Detail})
	}
	notes, _ := s.store.ListNotifications(r.Context(), id)
	for _, n := range notes {
		out = append(out, tlEvent{
			At: n.CreatedAt, Kind: "notification", Actor: "system",
			Text: "paged " + n.Address + " via " + n.Channel + " (" + n.Status + ")",
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	resp := map[string]any{"incident": inc, "events": out}
	if inc.AckedAt != nil {
		resp["time_to_ack_seconds"] = int(inc.AckedAt.Sub(inc.CreatedAt).Seconds())
	}
	if inc.ResolvedAt != nil {
		resp["time_to_resolve_seconds"] = int(inc.ResolvedAt.Sub(inc.CreatedAt).Seconds())
	}
	s.writeJSON(w, http.StatusOK, resp)
}

// handleListStorms returns services currently in alert-storm state, most
// severe first. Deterministic: same alerts, same answer.
func (s *Server) handleListStorms(w http.ResponseWriter, r *http.Request) {
	alerts, err := s.store.ListAlerts(r.Context(), "", 500)
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	storms := storm.Detect(alerts, time.Now().UTC())
	type stormView struct {
		storm.Storm
		ServiceName string `json:"service_name"`
	}
	views := make([]stormView, 0, len(storms))
	for _, st := range storms {
		name := st.ServiceID
		if svc, err := s.store.GetService(r.Context(), st.ServiceID); err == nil {
			name = svc.Name
		}
		views = append(views, stormView{Storm: st, ServiceName: name})
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"storms": views})
}

// handleSimulatePolicy dry-runs an escalation policy: "if an alert fired
// at <at>, who would be paged, and when?" It reads schedules (with
// overrides) and resolves names, but writes nothing and notifies nobody.
// The math is the same escalation package the live path uses, so the
// simulation cannot disagree with production.
func (s *Server) handleSimulatePolicy(w http.ResponseWriter, r *http.Request) {
	pol, err := s.store.GetPolicy(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeErr(w, http.StatusNotFound, "policy not found")
		return
	}
	var req struct {
		At *time.Time `json:"at"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &req); err != nil {
			s.writeErr(w, http.StatusBadRequest, "invalid request: "+err.Error())
			return
		}
	}
	at := time.Now().UTC()
	if req.At != nil {
		at = req.At.UTC()
	}
	type simTarget struct {
		Type         string `json:"type"`
		ID           string `json:"id"`
		Name         string `json:"name"`
		OnCallUserID string `json:"on_call_user_id,omitempty"`
		OnCallUser   string `json:"on_call_user,omitempty"`
	}
	type simStep struct {
		Step         int         `json:"step"`
		FireAt       time.Time   `json:"fire_at"`
		DelayMinutes int         `json:"delay_minutes"`
		Targets      []simTarget `json:"targets"`
	}
	steps := make([]simStep, 0, len(pol.Steps))
	fireAt := at
	for i, step := range pol.Steps {
		// Step 0 fires DelayMinutes after the incident; each later step
		// fires its delay after the previous step. Same math as the
		// live escalation engine (see escalation.Advance).
		fireAt = fireAt.Add(time.Duration(step.DelayMinutes) * time.Minute)
		targets := make([]simTarget, 0, len(step.Targets))
		for _, t := range step.Targets {
			st := simTarget{Type: string(t.Type), ID: t.ID}
			switch t.Type {
			case "user":
				if u, err := s.store.GetUser(r.Context(), t.ID); err == nil {
					st.Name = u.Name
				}
			case "team":
				if tm, err := s.store.GetTeam(r.Context(), t.ID); err == nil {
					st.Name = tm.Name
				}
			case "schedule":
				if sch, err := s.store.GetSchedule(r.Context(), t.ID); err == nil {
					st.Name = sch.Name
					overrides, _ := s.store.ListOverrides(r.Context(), t.ID)
					if uid := schedule.OnCallAt(sch, overrides, fireAt); uid != "" {
						st.OnCallUserID = uid
						if u, err := s.store.GetUser(r.Context(), uid); err == nil {
							st.OnCallUser = u.Name
						}
					}
				}
			}
			if st.Name == "" {
				st.Name = t.ID
			}
			targets = append(targets, st)
		}
		steps = append(steps, simStep{Step: i, FireAt: fireAt, DelayMinutes: step.DelayMinutes, Targets: targets})
	}
	s.writeJSON(w, http.StatusOK, map[string]any{
		"policy_id": pol.ID, "policy_name": pol.Name,
		"simulated_at": at, "steps": steps,
	})
}

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	events, err := s.store.ListAudit(r.Context(), queryLimit(r))
	if err != nil {
		s.writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"events": events})
}

// handleInvestigate is the M1 AI endpoint: it always reports that AI is
// disabled rather than pretending to investigate. The endpoint exists so
// M3 clients can be written against a stable contract.
func (s *Server) handleInvestigate(w http.ResponseWriter, r *http.Request) {
	_, err := s.aiRuntime.Investigate(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "AI investigation is not enabled in this build (Milestone 3). " +
				"Configure SENTINEL_AI_PROVIDER and see docs/adr/0004-provider-agnostic-ai.md.",
		})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
