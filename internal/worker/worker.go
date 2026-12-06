// Package worker runs Sentinel's background loops. In M1 there is one:
// the escalation ticker, which calls Service.ProcessEscalations on an
// interval. The ticker is the only thing that advances escalation after
// step 0 — step 0 fires synchronously at ingestion, so a page is never
// more than one tick late, and never depends on the worker being alive
// for the first notification.
//
// The worker is deliberately dumb: all decisions live in the service and
// escalation packages. If the worker dies, paging degrades to step 0
// only; the audit log shows the gap.
package worker

import (
	"context"
	"log"
	"time"

	"github.com/agentbantu-wq/sentinel/internal/service"
)

// EscalationWorker ticks ProcessEscalations until ctx is done.
type EscalationWorker struct {
	svc      *service.Service
	interval time.Duration
	logger   *log.Logger
}

// NewEscalationWorker builds a worker. interval of 0 defaults to 15s.
func NewEscalationWorker(svc *service.Service, interval time.Duration, logger *log.Logger) *EscalationWorker {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	if logger == nil {
		logger = log.Default()
	}
	return &EscalationWorker{svc: svc, interval: interval, logger: logger}
}

// Run blocks until ctx is cancelled.
func (w *EscalationWorker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fired, err := w.svc.ProcessEscalations(ctx)
			if err != nil {
				w.logger.Printf("escalation worker error: %v", err)
				continue
			}
			if fired > 0 {
				w.logger.Printf("escalation worker fired %d step(s)", fired)
			}
		}
	}
}
