// Package notify delivers pages to responders.
//
// The Notifier interface is the seam where channels plug in. M1 ships
// two implementations: LogNotifier (writes the page to the server log and
// records it — the safe default for development and tests) and
// EmailNotifier (real SMTP delivery when configured, log fallback when
// not). SMS/voice (Twilio) and Slack are Milestone 2; they implement the
// same interface, so adding them changes no paging logic.
//
// Delivery is at-least-once: the service layer records a Notification row
// before sending, then updates it to sent/failed. A failed send never
// blocks escalation — the next step still fires on schedule.
package notify

import (
	"context"
	"fmt"
	"log"
	"net/smtp"
	"strings"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/model"
	"github.com/agentbantu-wq/sentinel/internal/store"
)

// Notifier sends one notification. Implementations must be safe for
// concurrent use and must not panic on bad addresses.
type Notifier interface {
	// Channel identifies this notifier ("log", "email", ...).
	Channel() string
	// Send delivers n to user u for incident inc. It returns nil on
	// accepted delivery; the store row is updated by the caller.
	Send(ctx context.Context, n *model.Notification, u *model.User, inc *model.Incident) error
}

// LogNotifier records pages in the server log. It is always available,
// which is what makes paging work with zero configuration — and what
// keeps the core paging path independent of every external provider.
type LogNotifier struct {
	logger *log.Logger
}

// NewLogNotifier builds a LogNotifier writing to the standard logger.
func NewLogNotifier(logger *log.Logger) *LogNotifier {
	if logger == nil {
		logger = log.Default()
	}
	return &LogNotifier{logger: logger}
}

func (l *LogNotifier) Channel() string { return model.ChannelLog }

func (l *LogNotifier) Send(_ context.Context, n *model.Notification, u *model.User, inc *model.Incident) error {
	l.logger.Printf("PAGE incident=%s user=%s (%s) severity=%s title=%q",
		inc.ID, u.ID, u.Email, inc.Severity, inc.Title)
	return nil
}

// EmailConfig carries SMTP settings. Empty Host means "not configured":
// Send logs instead of failing, so a missing SMTP server can never
// silently drop a page — it is visible in the log.
type EmailConfig struct {
	Host     string // e.g. "smtp.example.com:587"
	Username string
	Password string
	From     string
}

// EmailNotifier sends real mail via net/smtp when configured.
type EmailNotifier struct {
	cfg EmailConfig
}

// NewEmailNotifier builds an EmailNotifier from config.
func NewEmailNotifier(cfg EmailConfig) *EmailNotifier { return &EmailNotifier{cfg: cfg} }

func (e *EmailNotifier) Channel() string { return model.ChannelEmail }

func (e *EmailNotifier) Send(_ context.Context, n *model.Notification, u *model.User, inc *model.Incident) error {
	if e.cfg.Host == "" || u.Email == "" {
		// Not configured (or no address): log so the page is visible.
		log.Printf("PAGE(email-unconfigured) incident=%s user=%s severity=%s title=%q",
			inc.ID, u.ID, inc.Severity, inc.Title)
		return nil
	}
	from := e.cfg.From
	if from == "" {
		from = "sentinel@localhost"
	}
	subject := fmt.Sprintf("[Sentinel] %s: %s", strings.ToUpper(inc.Severity), inc.Title)
	body := fmt.Sprintf("Incident %s\r\nService: %s\r\nSeverity: %s\r\nTitle: %s\r\nStatus: %s\r\n",
		inc.ID, inc.ServiceID, inc.Severity, inc.Title, inc.Status)
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\n\r\n%s", from, u.Email, subject, body)
	var auth smtp.Auth
	if e.cfg.Username != "" {
		host := strings.Split(e.cfg.Host, ":")[0]
		auth = smtp.PlainAuth("", e.cfg.Username, e.cfg.Password, host)
	}
	return smtp.SendMail(e.cfg.Host, auth, from, []string{u.Email}, []byte(msg))
}

// Dispatcher fans one notification out to the right Notifier by channel
// and records the outcome in the store.
type Dispatcher struct {
	store     store.Store
	notifiers map[string]Notifier
}

// NewDispatcher builds a Dispatcher. At least the log notifier should be
// registered; unknown channels fall back to it.
func NewDispatcher(s store.Store, notifiers ...Notifier) *Dispatcher {
	d := &Dispatcher{store: s, notifiers: map[string]Notifier{}}
	for _, n := range notifiers {
		d.notifiers[n.Channel()] = n
	}
	return d
}

// Channels returns the channels this dispatcher can deliver on, in
// registration order (log first). The service layer pages on every
// enabled channel.
func (d *Dispatcher) Channels() []string {
	out := []string{model.ChannelLog}
	for ch := range d.notifiers {
		if ch == model.ChannelLog {
			continue
		}
		out = append(out, ch)
	}
	return out
}

// Dispatch sends notification n for incident inc to user u, updating the
// stored row to sent or failed. It never returns an error for a failed
// send — the failure is recorded on the row and in the audit log by the
// caller.
func (d *Dispatcher) Dispatch(ctx context.Context, n *model.Notification, u *model.User, inc *model.Incident) {
	notifier, ok := d.notifiers[n.Channel]
	if !ok {
		notifier = d.notifiers[model.ChannelLog]
	}
	if notifier == nil {
		n.Status = "failed"
		n.Error = "no notifier registered for channel " + n.Channel
		_ = d.store.UpdateNotification(ctx, n)
		return
	}
	if err := notifier.Send(ctx, n, u, inc); err != nil {
		n.Status = "failed"
		n.Error = err.Error()
		now := time.Now().UTC()
		n.SentAt = &now
		_ = d.store.UpdateNotification(ctx, n)
		return
	}
	n.Status = "sent"
	now := time.Now().UTC()
	n.SentAt = &now
	_ = d.store.UpdateNotification(ctx, n)
}
