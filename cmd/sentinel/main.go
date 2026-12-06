// Command sentinel is the Sentinel server: an AI-native on-call and
// incident response platform (Milestone 1: deterministic paging).
//
// Configuration is by environment:
//
//	SENTINEL_ADDR        listen address (default :8080)
//	SENTINEL_STORE       "memory" (default) or "postgres"
//	SENTINEL_DATABASE_URL  Postgres DSN (required when STORE=postgres)
//	SENTINEL_ADMIN_EMAIL   bootstrap admin email (default admin@sentinel.local)
//	SENTINEL_ADMIN_PASSWORD bootstrap admin password; if unset, a random
//	                       one is generated and printed once at startup.
//	SENTINEL_SMTP_HOST     e.g. smtp.example.com:587 (email notifications)
//	SENTINEL_SMTP_USER / SENTINEL_SMTP_PASS / SENTINEL_SMTP_FROM
//	SENTINEL_AI_PROVIDER   (M3; unset in M1 — AI stays disabled)
//	SENTINEL_ESCALATION_INTERVAL  worker tick (default 15s)
//
// The server works with zero configuration: memory store, log notifier,
// AI disabled. Paging works in that mode — that is the point (ADR-0002).
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/agentbantu-wq/sentinel"
	"github.com/agentbantu-wq/sentinel/internal/ai"
	"github.com/agentbantu-wq/sentinel/internal/auth"
	"github.com/agentbantu-wq/sentinel/internal/httpapi"
	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/notify"
	"github.com/agentbantu-wq/sentinel/internal/service"
	"github.com/agentbantu-wq/sentinel/internal/store"
	"github.com/agentbantu-wq/sentinel/internal/worker"
)

// uiHTML is the command-center page embedded in the binary so the UI
// serves no matter which directory the binary is started from.
// SENTINEL_WEB_DIR overrides it with a directory on disk.
var uiHTML = sentinel.UIHTML

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func randomPassword() string {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "change-me-immediately"
	}
	return hex.EncodeToString(b[:])
}

func main() {
	var showVersion bool
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.Parse()
	if showVersion {
		fmt.Println("sentinel 0.2.0 (deterministic paging + command center)")
		return
	}

	logger := log.New(os.Stdout, "sentinel ", log.LstdFlags|log.Lmsgprefix)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// --- Store ---
	storeKind := env("SENTINEL_STORE", "memory")
	var st store.Store
	var err error
	switch storeKind {
	case "postgres":
		dsn := os.Getenv("SENTINEL_DATABASE_URL")
		if dsn == "" {
			logger.Fatal("SENTINEL_STORE=postgres requires SENTINEL_DATABASE_URL")
		}
		st, err = store.NewPostgresStore(ctx, dsn)
		if err != nil {
			logger.Fatalf("postgres store: %v", err)
		}
	case "memory":
		st = store.NewMemoryStore()
	default:
		logger.Fatalf("unknown SENTINEL_STORE %q (want memory or postgres)", storeKind)
	}
	defer st.Close()

	// --- Notifiers ---
	notifiers := []notify.Notifier{notify.NewLogNotifier(logger)}
	if host := os.Getenv("SENTINEL_SMTP_HOST"); host != "" {
		notifiers = append(notifiers, notify.NewEmailNotifier(notify.EmailConfig{
			Host:     host,
			Username: os.Getenv("SENTINEL_SMTP_USER"),
			Password: os.Getenv("SENTINEL_SMTP_PASS"),
			From:     env("SENTINEL_SMTP_FROM", "sentinel@localhost"),
		}))
		logger.Printf("email notifications enabled via %s", host)
	}
	dispatcher := notify.NewDispatcher(st, notifiers...)

	// --- Service + AI runtime (disabled in M1) ---
	svc := service.New(st, dispatcher)
	aiRuntime := ai.NewDisabledRuntime(nil)
	if p := os.Getenv("SENTINEL_AI_PROVIDER"); p != "" {
		logger.Printf("AI provider %q requested, but no provider is implemented in Milestone 1 — AI stays disabled (see docs/adr/0004-provider-agnostic-ai.md)", p)
	}

	// --- Bootstrap admin ---
	bootstrapAdmin(ctx, st, logger)

	// --- HTTP server ---
	srv := httpapi.New(httpapi.Config{
		Store:     st,
		Service:   svc,
		AIRuntime: aiRuntime,
		Logger:    logger,
		WebDir:    os.Getenv("SENTINEL_WEB_DIR"),
		UIHTML:    uiHTML,
	})
	httpServer := &http.Server{
		Addr:         env("SENTINEL_ADDR", ":8080"),
		Handler:      srv.Handler(),
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
	}

	// --- Escalation worker ---
	interval := 15 * time.Second
	if v := os.Getenv("SENTINEL_ESCALATION_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			interval = d
		}
	}
	w := worker.NewEscalationWorker(svc, interval, logger)
	go w.Run(ctx)

	logger.Printf("sentinel 0.2.0 listening on %s (store=%s)", httpServer.Addr, storeKind)
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatalf("http server: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	logger.Println("sentinel stopped")
}

// bootstrapAdmin creates the first admin user if the store has no users.
// The password comes from SENTINEL_ADMIN_PASSWORD, or is generated and
// printed once (it is never written to disk).
func bootstrapAdmin(ctx context.Context, st store.Store, logger *log.Logger) {
	users, err := st.ListUsers(ctx)
	if err != nil {
		logger.Fatalf("bootstrap admin: %v", err)
	}
	if len(users) > 0 {
		return
	}
	email := env("SENTINEL_ADMIN_EMAIL", "admin@sentinel.local")
	password := os.Getenv("SENTINEL_ADMIN_PASSWORD")
	generated := false
	if password == "" {
		password = randomPassword()
		generated = true
	} else if len(password) < 8 {
		// Same floor as user creation: a short bootstrap password must
		// fail loudly at startup, not silently create a weak admin.
		logger.Fatalf("bootstrap admin: SENTINEL_ADMIN_PASSWORD must be at least 8 characters")
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		logger.Fatalf("bootstrap admin: %v", err)
	}
	u := &model.User{
		Name:         "Administrator",
		Email:        email,
		Role:         "admin",
		PasswordHash: hash,
		CreatedAt:    time.Now().UTC(),
	}
	if err := st.CreateUser(ctx, u); err != nil {
		logger.Fatalf("bootstrap admin: %v", err)
	}
	if generated {
		logger.Printf("BOOTSTRAP ADMIN: email=%s password=%s (generated — change it after first login)", email, password)
	} else {
		logger.Printf("bootstrap admin created: %s", email)
	}
}
